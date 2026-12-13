import AVFoundation
import Foundation

@MainActor
final class CoreBridge: ObservableObject {
    @Published var listening = false
    @Published var liveText = ""
    @Published var status = "core not running"

    private var process: Process?
    private var stdinHandle: FileHandle?
    private var readBuffer = Data()
    private let writeQueue = DispatchQueue(label: "dedub.core.write")
    private let audio = AVAudioEngine()
    private var micSampleRate = 48000

    func toggle() {
        if listening {
            stop()
        } else {
            start()
        }
    }

    func start() {
        ensureRunning()
        liveText = ""
        send(["type": "start", "sampleRate": micSampleRate])
        listening = true
        status = "listening"
    }

    func stop() {
        send(["type": "stop"])
        listening = false
        status = "idle"
    }

    private func ensureRunning() {
        if process != nil { return }
        guard let path = Self.findCoreBinary() else {
            status = "core binary not found — run `just core` then `just run`"
            return
        }
        let p = Process()
        p.executableURL = URL(fileURLWithPath: path)
        let inPipe = Pipe()
        let outPipe = Pipe()
        p.standardInput = inPipe
        p.standardOutput = outPipe
        p.terminationHandler = { [weak self] _ in
            DispatchQueue.main.async { self?.status = "core exited" }
        }
        outPipe.fileHandleForReading.readabilityHandler = { [weak self] fh in
            let data = fh.availableData
            guard !data.isEmpty else { return }
            DispatchQueue.main.async { self?.consume(data) }
        }
        do {
            try p.run()
            process = p
            stdinHandle = inPipe.fileHandleForWriting
            status = "starting core…"
            send(["type": "hello"])
            installAudioTap()
        } catch {
            status = "failed to start core: \(error.localizedDescription)"
        }
    }

    private func installAudioTap() {
        let input = audio.inputNode
        let format = input.outputFormat(forBus: 0)
        if format.sampleRate > 0 {
            micSampleRate = Int(format.sampleRate)
        }
        input.installTap(onBus: 0, bufferSize: 1024, format: format) { [weak self] buffer, _ in
            guard let ch = buffer.floatChannelData?[0] else { return }
            let frames = Array(UnsafeBufferPointer(start: ch, count: Int(buffer.frameLength)))
            DispatchQueue.main.async {
                guard let self, self.listening else { return }
                self.send(["type": "audio", "pcm": frames])
            }
        }
        try? audio.start()
    }

    private func send(_ object: [String: Any]) {
        guard let handle = stdinHandle,
              let data = try? JSONSerialization.data(withJSONObject: object) else { return }
        writeQueue.async { handle.write(data) }
    }

    private func consume(_ data: Data) {
        readBuffer.append(data)
        while let nl = readBuffer.firstIndex(of: 0x0a) {
            let line = readBuffer[readBuffer.startIndex..<nl]
            readBuffer = Data(readBuffer[readBuffer.index(after: nl)...])
            guard let m = try? JSONDecoder().decode(CoreMessage.self, from: Data(line)) else { continue }
            switch m.type {
            case "ready":
                status = "connected"
            case "partial":
                liveText = m.text ?? ""
            case "final":
                liveText = m.text ?? ""
            case "error":
                status = m.text ?? "error"
            default:
                break
            }
        }
    }

    private struct CoreMessage: Decodable {
        let type: String
        let text: String?
    }

    private static func findCoreBinary() -> String? {
        let candidates = [
            ProcessInfo.processInfo.environment["DEDUB_CORE"],
            "dedub-core",
            "../dedub-core",
            "../../dedub-core",
        ].compactMap { $0 }
        for c in candidates where FileManager.default.isExecutableFile(atPath: c) {
            return c
        }
        return nil
    }
}