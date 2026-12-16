import AppKit
import DedubKit
import SwiftUI

/// Floating overlay: a 120fps Metal hexagon jewel in a frosted capsule
/// at the bottom of the screen during dictation and post-dictation quick feedback.
struct OverlayView: View {
    @EnvironmentObject var core: CoreBridge

    private var visible: Bool {
#if DEDUB_EXPERIMENTAL
        QuickFeedbackVisibility.isOverlayVisible(
            overlayPillEnabled: core.overlayPillEnabled,
            isDictationActiveOrPeeking: core.state != .hidden || core.peeking,
            quickFeedbackEnabled: core.quickFeedbackEnabled,
            hasFeedbackPrompt: core.quickFeedbackPrompt != nil
        )
#else
        core.overlayPillEnabled && (core.state != .hidden || core.peeking)
#endif
    }

    private var interactive: Bool {
#if DEDUB_EXPERIMENTAL
        QuickFeedbackVisibility.isInteractiveFeedbackActive(
            quickFeedbackEnabled: core.quickFeedbackEnabled,
            hasFeedbackPrompt: core.quickFeedbackPrompt != nil
        )
#else
        false
#endif
    }

    private var strokeColor: Color {
#if DEDUB_EXPERIMENTAL
        if let prompt = core.quickFeedbackPrompt, core.quickFeedbackEnabled {
            return prompt.ratedBad
                ? Color.orange.opacity(0.45)
                : Color(red: 1.0, green: 0.78, blue: 0.38).opacity(0.42)
        }
#endif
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
            .animation(.spring(duration: 0.32, bounce: 0.18), value: visible)
            .allowsHitTesting(interactive)
            .frame(maxWidth: .infinity, alignment: .center)
            .padding(.horizontal, 24)
            .padding(.vertical, 16)
    }

    @ViewBuilder
    private var capsule: some View {
        if visible {
#if DEDUB_EXPERIMENTAL
            if let prompt = core.quickFeedbackPrompt, core.quickFeedbackEnabled {
                feedbackCapsule(prompt)
            } else {
                standardCapsule
            }
#else
            standardCapsule
#endif
        } else {
            Capsule()
                .fill(.ultraThinMaterial)
                .overlay(Capsule().strokeBorder(.white.opacity(0.12)))
                .frame(width: 220, height: 46)
        }
    }

    private var standardCapsule: some View {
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
    }

#if DEDUB_EXPERIMENTAL
    private func feedbackCapsule(_ prompt: QuickFeedbackPrompt) -> some View {
        HStack(spacing: 8) {
            Image(systemName: prompt.ratedBad ? "flag.fill" : "checkmark.circle.fill")
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(prompt.ratedBad ? Color.orange : Color.green.opacity(0.9))

            Text(prompt.ratedBad ? "Flagged" : (prompt.previewText.isEmpty ? "Saved" : prompt.previewText))
                .font(.system(size: 13, weight: .medium))
                .foregroundStyle(.primary)
                .lineLimit(1)
                .truncationMode(.head)

            if prompt.ratedBad {
                Button {
                    core.openCorrectionForQuickFeedback()
                } label: {
                    Image(systemName: "pencil")
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundStyle(.primary)
                        .frame(width: 26, height: 26)
                        .background(Circle().fill(.white.opacity(0.12)))
                }
                .buttonStyle(.plain)
                .help("Edit intended text in History")
            } else {
                HStack(spacing: 4) {
                    Button {
                        core.submitQuickFeedbackGood()
                    } label: {
                        Image(systemName: "hand.thumbsup")
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(.primary)
                            .frame(width: 26, height: 26)
                            .background(Circle().fill(.white.opacity(0.10)))
                    }
                    .buttonStyle(.plain)
                    .help("Mark Good")

                    Button {
                        core.submitQuickFeedbackBad()
                    } label: {
                        Image(systemName: "hand.thumbsdown")
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(.primary)
                            .frame(width: 26, height: 26)
                            .background(Circle().fill(.white.opacity(0.10)))
                    }
                    .buttonStyle(.plain)
                    .help("Mark Bad")
                }
            }
        }
        .padding(.leading, 14)
        .padding(.trailing, 12)
        .frame(minWidth: prompt.ratedBad ? 156 : 220, maxWidth: 460, minHeight: 42)
        .capsuleSurface(stroke: strokeColor)
    }
#endif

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
