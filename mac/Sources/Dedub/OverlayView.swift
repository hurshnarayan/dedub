import AppKit
import SwiftUI

/// Floating overlay: a 120fps Metal hexagon jewel in a click-through capsule
/// that appears at the bottom of the screen during dictation.
struct OverlayView: View {
    @EnvironmentObject var core: CoreBridge

    private var visible: Bool {
        core.overlayPillEnabled && (core.state != .hidden || core.peeking)
    }

    private var strokeColor: Color {
        switch core.state {
        case .recording:
            return Color(red: 0.38, green: 0.68, blue: 1.0).opacity(0.28 + 0.35 * core.micLevel)
        case .transcribing:
            return Color(red: 1.0, green: 0.56, blue: 0.22).opacity(0.45)
        case .completed:
            return Color(red: 1.0, green: 0.78, blue: 0.38).opacity(0.42)
        case .failed:
            return Color.orange.opacity(0.45)
        case .hidden:
            return Color.white.opacity(0.14)
        }
    }

    var body: some View {
        capsule
            .opacity(visible ? 1 : 0)
            .scaleEffect(visible ? 1 : 0.82, anchor: .center)
            .animation(.spring(duration: 0.35, bounce: 0.2), value: visible)
            .allowsHitTesting(false)
            .frame(maxWidth: .infinity, alignment: .center)
            .padding(.horizontal, 24)
            .padding(.vertical, 16)
    }

    @ViewBuilder
    private var capsule: some View {
        if visible {
            HStack(spacing: 10) {
                PillHaloView(state: core.state, level: core.micLevel)
                    .frame(width: 34, height: 34)
                Text(label)
                    .font(.system(size: 13.5, weight: .medium))
                    .foregroundStyle(core.state == .failed ? .secondary : .primary)
                    .lineLimit(1)
                    .truncationMode(.head)
            }
            .padding(.leading, 12)
            .padding(.trailing, 20)
            .frame(minWidth: 220, maxWidth: 560, minHeight: 46)
            .capsuleSurface(stroke: strokeColor)
        } else {
            // Placeholder keeps the capsule at a stable size while faded out.
            Capsule()
                .fill(.ultraThinMaterial)
                .overlay(Capsule().strokeBorder(.white.opacity(0.12)))
                .frame(width: 220, height: 46)
        }
    }

    private var label: String {
        switch core.state {
        case .hidden:
            return "Dedub"
        case .recording:
            return core.liveText.isEmpty ? "Listening…" : core.liveText
        case .transcribing:
            return "Transcribing…"
        case .completed:
            return core.liveText.isEmpty ? "Nothing heard" : core.liveText
        case .failed:
            return core.status.isEmpty ? "Something went wrong" : core.status
        }
    }
}

private extension View {
    func capsuleSurface(stroke: Color) -> some View {
        self.background(
            Capsule()
                .fill(.ultraThinMaterial)
                .overlay(Capsule().strokeBorder(stroke, lineWidth: 1))
        )
    }
}
