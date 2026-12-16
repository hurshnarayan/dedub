#if DEDUB_EXPERIMENTAL
import Foundation

public struct QuickFeedbackPrompt: Equatable, Sendable {
    public let sessionID: UUID
    public let previewText: String
    public var ratedBad: Bool

    public init(sessionID: UUID, previewText: String, ratedBad: Bool = false) {
        self.sessionID = sessionID
        self.previewText = previewText
        self.ratedBad = ratedBad
    }
}

public enum QuickFeedbackVisibility {
    /// Post-dictation quick feedback must remain visible even when the user
    /// disabled the recording overlay pill (`overlayPillEnabled == false`).
    public static func isOverlayVisible(
        overlayPillEnabled: Bool,
        isDictationActiveOrPeeking: Bool,
        quickFeedbackEnabled: Bool,
        hasFeedbackPrompt: Bool
    ) -> Bool {
        let showDictationPill = overlayPillEnabled && isDictationActiveOrPeeking
        let showFeedbackPill = quickFeedbackEnabled && hasFeedbackPrompt
        return showDictationPill || showFeedbackPill
    }

    public static func isInteractiveFeedbackActive(
        quickFeedbackEnabled: Bool,
        hasFeedbackPrompt: Bool
    ) -> Bool {
        quickFeedbackEnabled && hasFeedbackPrompt
    }
}
#endif
