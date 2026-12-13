import Accelerate
import AVFoundation
import CoreAudio
import Foundation

/// Core Audio input device descriptor for picking a physical microphone even
/// when a virtual loopback or Bluetooth headset is the system default.
struct InputDevice: Equatable {
    let id: AudioDeviceID
    let name: String
    let uid: String
    let builtIn: Bool

    static func all() -> [InputDevice] {
        var address = AudioObjectPropertyAddress(
            mSelector: kAudioHardwarePropertyDevices,
            mScope: kAudioObjectPropertyScopeGlobal,
            mElement: kAudioObjectPropertyElementMain
        )
        var size: UInt32 = 0
        guard AudioObjectGetPropertyDataSize(
            AudioObjectID(kAudioObjectSystemObject), &address, 0, nil, &size
        ) == noErr, size > 0 else { return [] }

        var ids = [AudioDeviceID](repeating: 0, count: Int(size) / MemoryLayout<AudioDeviceID>.size)
        guard AudioObjectGetPropertyData(
            AudioObjectID(kAudioObjectSystemObject), &address, 0, nil, &size, &ids
        ) == noErr else { return [] }

        return ids.compactMap { id in
            guard inputChannels(id) > 0 else { return nil }
            return InputDevice(
                id: id,
                name: stringProperty(id, kAudioObjectPropertyName),
                uid: stringProperty(id, kAudioDevicePropertyDeviceUID),
                builtIn: transport(id) == kAudioDeviceTransportTypeBuiltIn
            )
        }
    }

    private static func inputChannels(_ id: AudioDeviceID) -> Int {
        var address = AudioObjectPropertyAddress(
            mSelector: kAudioDevicePropertyStreamConfiguration,
            mScope: kAudioObjectPropertyScopeInput,
            mElement: kAudioObjectPropertyElementMain
        )
        var size: UInt32 = 0
        guard AudioObjectGetPropertyDataSize(id, &address, 0, nil, &size) == noErr, size > 0 else {
            return 0
        }
        let raw = UnsafeMutableRawPointer.allocate(
            byteCount: Int(size),
            alignment: MemoryLayout<AudioBufferList>.alignment
        )
        defer { raw.deallocate() }
        guard AudioObjectGetPropertyData(id, &address, 0, nil, &size, raw) == noErr else { return 0 }
        let list = UnsafeMutableAudioBufferListPointer(raw.assumingMemoryBound(to: AudioBufferList.self))
        return list.reduce(0) { $0 + Int($1.mNumberChannels) }
    }

    private static func transport(_ id: AudioDeviceID) -> UInt32 {
        var address = AudioObjectPropertyAddress(
            mSelector: kAudioDevicePropertyTransportType,
            mScope: kAudioObjectPropertyScopeGlobal,
            mElement: kAudioObjectPropertyElementMain
        )
        var value: UInt32 = 0
        var size = UInt32(MemoryLayout<UInt32>.size)
        AudioObjectGetPropertyData(id, &address, 0, nil, &size, &value)
        return value
    }

    private static func stringProperty(_ id: AudioDeviceID, _ selector: AudioObjectPropertySelector) -> String {
        var address = AudioObjectPropertyAddress(
            mSelector: selector,
            mScope: kAudioObjectPropertyScopeGlobal,
            mElement: kAudioObjectPropertyElementMain
        )
        var name: Unmanaged<CFString>?
        var size = UInt32(MemoryLayout<Unmanaged<CFString>?>.size)
        guard AudioObjectGetPropertyData(id, &address, 0, nil, &size, &name) == noErr, let name else {
            return "Unknown"
        }
        return name.takeRetainedValue() as String
    }
}

/// Warm 16 kHz mono Float32 microphone capture built on AVCaptureSession.
/// Keeping the session running between recordings removes hardware spin-up
/// latency and preserves a short preroll so the first syllable is never lost.
final class AudioCapture: NSObject, AVCaptureAudioDataOutputSampleBufferDelegate, @unchecked Sendable {
    static let sampleRate = 16000
    private static let prerollCount = sampleRate * 3 / 10 // 300ms

    private let session = AVCaptureSession()
    private let output = AVCaptureAudioDataOutput()
    private let sampleQueue = DispatchQueue(label: "dedub.capture.samples")
    private let controlQueue = DispatchQueue(label: "dedub.capture.control")
    private let lock = NSLock()

    private var recording = false
    private var warm = true
    private var quietBoost = false
    private var preroll: [Float] = []
    private(set) var deviceName = "No Microphone"
    private(set) var activeDeviceUID: String?

    var onLevel: ((Double) -> Void)?
    var onSamples: (([Float]) -> Void)?

    static func authorizationStatus() -> AVAuthorizationStatus {
        AVCaptureDevice.authorizationStatus(for: .audio)
    }

    static func requestPermission(_ completion: @escaping @Sendable (Bool) -> Void) {
        switch authorizationStatus() {
        case .authorized:
            completion(true)
        case .notDetermined:
            AVCaptureDevice.requestAccess(for: .audio) { granted in
                completion(granted)
            }
        default:
            completion(false)
        }
    }

    /// Configures (or reconfigures) the capture session for the given device UID,
    /// or the system default audio input when nil.
    func configure(deviceUID: String?) throws {
        let device: AVCaptureDevice?
        if let deviceUID, let matched = AVCaptureDevice(uniqueID: deviceUID) {
            device = matched
        } else {
            device = AVCaptureDevice.default(for: .audio)
        }
        guard let captureDevice = device else {
            throw NSError(
                domain: "dedub.capture",
                code: 1,
                userInfo: [NSLocalizedDescriptionKey: "No microphone found"]
            )
        }

        let input = try AVCaptureDeviceInput(device: captureDevice)
        controlQueue.sync {
            if session.isRunning { session.stopRunning() }
            session.beginConfiguration()
            for oldInput in session.inputs { session.removeInput(oldInput) }
            for oldOutput in session.outputs { session.removeOutput(oldOutput) }

            guard session.canAddInput(input), session.canAddOutput(output) else {
                session.commitConfiguration()
                return
            }
            session.addInput(input)
            session.addOutput(output)
            output.audioSettings = [
                AVFormatIDKey: kAudioFormatLinearPCM,
                AVSampleRateKey: Self.sampleRate,
                AVNumberOfChannelsKey: 1,
                AVLinearPCMBitDepthKey: 32,
                AVLinearPCMIsFloatKey: true,
                AVLinearPCMIsBigEndianKey: false,
                AVLinearPCMIsNonInterleaved: false,
            ]
            output.setSampleBufferDelegate(self, queue: sampleQueue)
            session.commitConfiguration()
        }

        lock.lock()
        preroll.removeAll(keepingCapacity: true)
        deviceName = captureDevice.localizedName
        activeDeviceUID = captureDevice.uniqueID
        let shouldRunWarm = warm
        lock.unlock()

        controlQueue.async { [session] in
            if shouldRunWarm && !session.isRunning {
                session.startRunning()
            } else if !shouldRunWarm && session.isRunning {
                session.stopRunning()
            }
        }
    }

    func setWarm(_ enabled: Bool) {
        lock.lock()
        warm = enabled
        let isRec = recording
        if !enabled { preroll.removeAll(keepingCapacity: true) }
        lock.unlock()

        controlQueue.async { [session] in
            if enabled && !session.isRunning {
                session.startRunning()
            } else if !enabled && !isRec && session.isRunning {
                session.stopRunning()
            }
        }
    }

    func setQuietBoost(_ enabled: Bool) {
        lock.lock()
        quietBoost = enabled
        lock.unlock()
    }

    /// Starts streaming samples (immediately flushing the warm preroll buffer).
    func start() {
        lock.lock()
        let initial = warm ? preroll : []
        preroll.removeAll(keepingCapacity: true)
        recording = true
        lock.unlock()

        controlQueue.async { [session] in
            if !session.isRunning { session.startRunning() }
        }
        if !initial.isEmpty {
            onSamples?(initial)
        }
    }

    func stop() {
        lock.lock()
        recording = false
        let keepRunning = warm
        lock.unlock()
        if !keepRunning {
            controlQueue.async { [session] in
                if session.isRunning { session.stopRunning() }
            }
        }
    }

    func captureOutput(
        _ output: AVCaptureOutput,
        didOutput sampleBuffer: CMSampleBuffer,
        from connection: AVCaptureConnection
    ) {
        guard let block = CMSampleBufferGetDataBuffer(sampleBuffer) else { return }
        let length = CMBlockBufferGetDataLength(block)
        let count = length / MemoryLayout<Float>.size
        guard count > 0 else { return }

        var chunk = [Float](repeating: 0, count: count)
        guard CMBlockBufferCopyDataBytes(block, atOffset: 0, dataLength: length, destination: &chunk) == kCMBlockBufferNoErr else {
            return
        }

        var rms: Float = 0
        vDSP_rmsqv(chunk, 1, &rms, vDSP_Length(count))

        lock.lock()
        let applyBoost = quietBoost
        let isRecording = recording
        let keepWarm = warm
        lock.unlock()

        if applyBoost && rms > 0.0005 && rms < 0.04 {
            var gain = min(8.0, 0.08 / rms)
            vDSP_vsmul(chunk, 1, &gain, &chunk, 1, vDSP_Length(count))
            vDSP_rmsqv(chunk, 1, &rms, vDSP_Length(count))
        }

        let level = min(1.0, Double(rms) * 10.0)
        onLevel?(level)

        if !isRecording && keepWarm {
            lock.lock()
            preroll.append(contentsOf: chunk)
            if preroll.count > Self.prerollCount {
                preroll.removeFirst(preroll.count - Self.prerollCount)
            }
            lock.unlock()
        }

        if isRecording {
            onSamples?(chunk)
        }
    }
}
