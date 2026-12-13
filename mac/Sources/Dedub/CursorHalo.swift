import AppKit
import MetalKit
import SwiftUI

/// Compiles and shares the Metal shader pipeline for both the floating cursor
/// halo and the overlay pill jewel.
@MainActor
final class HaloShader {
    static let shared = HaloShader()

    let device: MTLDevice?
    let queue: MTLCommandQueue?
    let pipeline: MTLRenderPipelineState?

    private init() {
        guard let device = MTLCreateSystemDefaultDevice(),
              let queue = device.makeCommandQueue() else {
            self.device = nil
            self.queue = nil
            self.pipeline = nil
            return
        }
        self.device = device
        self.queue = queue
        do {
            let lib = try device.makeLibrary(source: Self.source, options: nil)
            let desc = MTLRenderPipelineDescriptor()
            desc.vertexFunction = lib.makeFunction(name: "halo_vertex")
            desc.fragmentFunction = lib.makeFunction(name: "halo_fragment")
            let att = desc.colorAttachments[0]!
            att.pixelFormat = .bgra8Unorm
            att.isBlendingEnabled = true
            att.sourceRGBBlendFactor = .one
            att.destinationRGBBlendFactor = .oneMinusSourceAlpha
            att.sourceAlphaBlendFactor = .one
            att.destinationAlphaBlendFactor = .oneMinusSourceAlpha
            self.pipeline = try device.makeRenderPipelineState(descriptor: desc)
        } catch {
            NSLog("dedub: halo shader failed: \(error)")
            self.pipeline = nil
        }
    }

    private static let source = """
    #include <metal_stdlib>
    using namespace metal;

    struct Out {
        float4 position [[position]];
        float2 uv;
    };

    struct Uniforms {
        float time;
        float busy;
        float radius;
        float side;
        float fade;
        float hot;
        float turnA;
        float turnB;
        float turnC;
        float level;
    };

    vertex Out halo_vertex(uint id [[vertex_id]]) {
        float2 p = float2((id << 1) & 2, id & 2);
        Out o;
        o.position = float4(p * 2.0 - 1.0, 0.0, 1.0);
        o.uv = p;
        return o;
    }

    float hexagon(float2 p, float r) {
        const float3 k = float3(-0.866025404, 0.5, 0.577350269);
        p = abs(p);
        p -= 2.0 * min(dot(k.xy, p), 0.0) * k.xy;
        p -= float2(clamp(p.x, -k.z * r, k.z * r), r);
        return length(p) * sign(p.y);
    }

    float2 rotate2d(float2 p, float a) {
        float c = cos(a), s = sin(a);
        return float2(c * p.x - s * p.y, s * p.x + c * p.y);
    }

    fragment float4 halo_fragment(Out in [[stage_in]], constant Uniforms& u [[buffer(0)]]) {
        float2 p = (in.uv - 0.5) * u.side;
        float t = u.time;
        float h = u.hot;
        float sScale = clamp(u.side / 220.0, 0.25, 1.0);

        float beat = mix(0.05 * sin(t * 5.0), 0.14 * pow(abs(sin(t * 7.0)), 6.0), h);
        float audioBoost = 1.0 + u.level * 0.28;
        float pulse = (1.0 + mix(u.busy, 1.0, h) * beat) * audioBoost;
        float r = u.radius * pulse;

        float2 a = rotate2d(p, u.turnA);
        float2 b = rotate2d(p, u.turnB);
        float angle = atan2(a.y, a.x);
        float jag = h * 1.3 * sScale * sin(angle * 18.0 + t * 28.0);
        float outer = abs(hexagon(a, r + jag)) - mix(1.2, 1.7, h) * max(sScale, 0.65);
        float inner = abs(hexagon(b, r * 0.70)) - 0.7 * max(sScale, 0.65);
        float2 c = rotate2d(p, u.turnC + 0.5);
        float third = h > 0.01 ? abs(hexagon(c, r * 1.32)) - 0.8 * max(sScale, 0.65) : 1e3;

        float3 cool = mix(
            float3(0.22, 0.48, 1.0),
            float3(0.58, 0.88, 1.0),
            0.5 + 0.5 * sin(angle * 2.0 + t * 1.4)
        );
        float3 warm = mix(
            float3(1.0, 0.35, 0.08),
            float3(1.0, 0.74, 0.22),
            0.5 + 0.5 * sin(angle * 3.0 + t * 8.0)
        );
        warm = mix(warm, float3(1.0, 0.18, 0.48), 0.22 + 0.22 * sin(t * 5.0));
        float3 tint = mix(cool, warm, h);

        float aa = max(1.0, 1.2 * sScale);
        float line = smoothstep(aa, 0.0, outer)
                   + 0.65 * smoothstep(aa, 0.0, inner)
                   + 0.55 * h * smoothstep(aa, 0.0, third);
        float glowFalloff = mix(0.22, 0.14, h) / max(sScale, 0.4);
        float glow = exp(-max(outer, 0.0) * glowFalloff) * (mix(0.45, 0.78, h) + u.level * 0.3)
                   + exp(-max(inner, 0.0) * (0.3 / max(sScale, 0.4))) * 0.28;

        float k = fract(t * 1.6);
        float ringR = mix(r, u.side * 0.42, k);
        float ring = h * smoothstep(2.0 * max(sScale, 0.6), 0.0, abs(hexagon(a, ringR))) * (1.0 - k) * 0.75;
        float edge = smoothstep(u.side * 0.5, u.side * 0.36, length(p));
        float alpha = clamp(line + glow + ring, 0.0, 1.0) * edge * u.fade;
        return float4(tint * alpha, alpha);
    }
    """
}

/// Click-through floating Metal halo that tracks the mouse cursor while
/// recording or transcribing.
@MainActor
final class CursorHalo: NSObject, MTKViewDelegate {
    private static let side: CGFloat = 200

    private var window: NSWindow?
    private var view: MTKView?
    private let startTime = CACurrentMediaTime()
    private var lastFrame = CACurrentMediaTime()

    private var busyTarget: Float = 0
    private var hotTarget: Float = 0
    private var levelTarget: Float = 0
    private var busy: Float = 0
    private var hot: Float = 0
    private var level: Float = 0
    private var fade: Float = 0
    private var leaving = false
    private var turnA: Float = 0
    private var turnB: Float = 0
    private var turnC: Float = 0
    private let baseRadius: Float = 20

    func prepare() {
        if window == nil { _ = setUp() }
    }

    func setLevel(_ newLevel: Double) {
        levelTarget = Float(max(0, min(1, newLevel)))
    }

    func show(busy: Bool, hot: Bool = false) {
        busyTarget = busy ? 1 : 0
        hotTarget = hot ? 1 : 0
        guard let window, let view else {
            if setUp() { show(busy: busy, hot: hot) }
            return
        }
        leaving = false
        guard view.isPaused else { return }
        fade = 0
        self.busy = busyTarget
        self.hot = hotTarget
        lastFrame = CACurrentMediaTime()
        followCursor()
        window.orderFrontRegardless()
        view.isPaused = false
    }

    func hide(now: Bool = false) {
        guard let view, !view.isPaused else { return }
        if now {
            remove()
        } else {
            leaving = true
        }
    }

    private func remove() {
        leaving = false
        view?.isPaused = true
        window?.orderOut(nil)
    }

    private func followCursor() {
        let p = NSEvent.mouseLocation
        let s = Self.side
        window?.setFrameOrigin(NSPoint(x: (p.x - s / 2).rounded(), y: (p.y - s / 2).rounded()))
    }

    private func setUp() -> Bool {
        let shader = HaloShader.shared
        guard let device = shader.device, shader.pipeline != nil, shader.queue != nil else {
            return false
        }
        let rect = NSRect(x: 0, y: 0, width: Self.side, height: Self.side)
        let v = MTKView(frame: rect, device: device)
        v.colorPixelFormat = .bgra8Unorm
        v.clearColor = MTLClearColor(red: 0, green: 0, blue: 0, alpha: 0)
        v.layer?.isOpaque = false
        v.preferredFramesPerSecond = 120
        v.isPaused = true
        v.delegate = self

        let w = NSWindow(
            contentRect: rect,
            styleMask: .borderless,
            backing: .buffered,
            defer: false
        )
        w.isOpaque = false
        w.backgroundColor = .clear
        w.hasShadow = false
        w.ignoresMouseEvents = true
        w.level = .screenSaver
        w.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
        w.isReleasedWhenClosed = false
        w.contentView = v
        window = w
        view = v
        return true
    }

    nonisolated func mtkView(_ view: MTKView, drawableSizeWillChange size: CGSize) {}

    nonisolated func draw(in view: MTKView) {
        MainActor.assumeIsolated { render(view) }
    }

    private func render(_ view: MTKView) {
        let shader = HaloShader.shared
        guard let pipeline = shader.pipeline,
              let queue = shader.queue,
              let pass = view.currentRenderPassDescriptor,
              let drawable = view.currentDrawable,
              let buffer = queue.makeCommandBuffer(),
              let enc = buffer.makeRenderCommandEncoder(descriptor: pass) else { return }

        followCursor()
        let now = CACurrentMediaTime()
        let dt = Float(min(now - lastFrame, 0.1))
        lastFrame = now

        if leaving {
            fade = max(fade - dt / 0.25, 0)
            if fade == 0 {
                enc.endEncoding()
                buffer.commit()
                remove()
                return
            }
        } else {
            fade = min(fade + dt / 0.08, 1)
        }

        let pop = 1 - fade
        let scale = 1 + 0.4 * pop * pop * pop
        let ease = 1 - exp(-dt / 0.12)
        busy += (busyTarget - busy) * ease
        hot += (hotTarget - hot) * ease
        level += (levelTarget - level) * (1 - exp(-dt / 0.06))

        func mix(_ a: Float, _ b: Float, _ t: Float) -> Float { a + (b - a) * t }
        turnA += dt * mix(mix(0.7, 1.8, busy), mix(3.2, 8.8, busy), hot)
        turnB -= dt * mix(mix(0.45, 1.2, busy), mix(2.2, 6.0, busy), hot)
        turnC += dt * 6

        var uniforms: [Float] = [
            Float(now - startTime),
            busy,
            baseRadius * scale,
            Float(Self.side),
            fade,
            hot,
            turnA,
            turnB,
            turnC,
            level,
        ]
        enc.setRenderPipelineState(pipeline)
        enc.setFragmentBytes(&uniforms, length: MemoryLayout<Float>.stride * uniforms.count, index: 0)
        enc.drawPrimitives(type: .triangle, vertexStart: 0, vertexCount: 3)
        enc.endEncoding()
        buffer.present(drawable)
        buffer.commit()
    }
}

/// Embedded Metal hexagon jewel for the bottom overlay pill.
struct PillHaloView: NSViewRepresentable {
    let state: OverlayState
    let level: Double

    func makeNSView(context: Context) -> PillHaloMTKView {
        PillHaloMTKView()
    }

    func updateNSView(_ nsView: PillHaloMTKView, context: Context) {
        nsView.update(state: state, level: level)
    }
}

@MainActor
final class PillHaloMTKView: MTKView, MTKViewDelegate {
    private let startTime = CACurrentMediaTime()
    private var lastFrame = CACurrentMediaTime()
    private var busyTarget: Float = 0
    private var hotTarget: Float = 0
    private var levelTarget: Float = 0
    private var busy: Float = 0
    private var hot: Float = 0
    private var level: Float = 0
    private var turnA: Float = 0
    private var turnB: Float = 0
    private var turnC: Float = 0

    init() {
        let shader = HaloShader.shared
        super.init(frame: NSRect(x: 0, y: 0, width: 34, height: 34), device: shader.device)
        colorPixelFormat = .bgra8Unorm
        clearColor = MTLClearColor(red: 0, green: 0, blue: 0, alpha: 0)
        layer?.isOpaque = false
        preferredFramesPerSecond = 120
        delegate = self
    }

    @available(*, unavailable)
    required init(coder: NSCoder) { fatalError() }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        isPaused = (window == nil)
    }

    func update(state: OverlayState, level: Double) {
        levelTarget = Float(max(0, min(1, level)))
        switch state {
        case .recording:
            busyTarget = 0.25
            hotTarget = 0
        case .transcribing:
            busyTarget = 1
            hotTarget = 0.85
        case .completed:
            busyTarget = 0.4
            hotTarget = 0.55
        case .failed:
            busyTarget = 0.8
            hotTarget = 1
        case .hidden:
            busyTarget = 0
            hotTarget = 0
        }
    }

    nonisolated func mtkView(_ view: MTKView, drawableSizeWillChange size: CGSize) {}

    nonisolated func draw(in view: MTKView) {
        MainActor.assumeIsolated { render() }
    }

    private func render() {
        let shader = HaloShader.shared
        guard let pipeline = shader.pipeline,
              let queue = shader.queue,
              let pass = currentRenderPassDescriptor,
              let drawable = currentDrawable,
              let buffer = queue.makeCommandBuffer(),
              let enc = buffer.makeRenderCommandEncoder(descriptor: pass) else { return }

        let now = CACurrentMediaTime()
        let dt = Float(min(now - lastFrame, 0.1))
        lastFrame = now

        let ease = 1 - exp(-dt / 0.12)
        busy += (busyTarget - busy) * ease
        hot += (hotTarget - hot) * ease
        level += (levelTarget - level) * (1 - exp(-dt / 0.06))

        func mix(_ a: Float, _ b: Float, _ t: Float) -> Float { a + (b - a) * t }
        turnA += dt * mix(mix(0.8, 2.0, busy), mix(3.4, 8.8, busy), hot)
        turnB -= dt * mix(mix(0.5, 1.3, busy), mix(2.3, 6.0, busy), hot)
        turnC += dt * 6

        let side = Float(max(bounds.width, 34))
        var uniforms: [Float] = [
            Float(now - startTime),
            busy,
            side * 0.25,
            side,
            1.0,
            hot,
            turnA,
            turnB,
            turnC,
            level,
        ]
        enc.setRenderPipelineState(pipeline)
        enc.setFragmentBytes(&uniforms, length: MemoryLayout<Float>.stride * uniforms.count, index: 0)
        enc.drawPrimitives(type: .triangle, vertexStart: 0, vertexCount: 3)
        enc.endEncoding()
        buffer.present(drawable)
        buffer.commit()
    }
}
