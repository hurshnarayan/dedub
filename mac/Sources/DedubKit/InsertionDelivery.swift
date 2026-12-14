import Foundation

public enum InsertionDelivery: String, Codable {
    case confirmed
    case sentUnconfirmed
    case clipboard
    case failed

    public var historyLabel: String {
        switch self {
        case .confirmed: "Inserted into active app"
        case .sentUnconfirmed: "Sent to active app, insertion unconfirmed"
        case .clipboard: "Copied to clipboard"
        case .failed: "Text saved in History"
        }
    }

    public static func afterEventPost(_ posted: Bool) -> Self {
        posted ? .sentUnconfirmed : .failed
    }

    public static func permitsDispatch(
        targetPID: Int32?,
        frontmostPID: Int32?,
        focusUnchanged: Bool,
        activityUnchanged: Bool
    ) -> Bool {
        targetPID != nil && targetPID == frontmostPID && focusUnchanged && activityUnchanged
    }
}
