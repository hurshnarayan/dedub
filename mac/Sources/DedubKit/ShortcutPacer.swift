import Foundation

/// Computes key-event pacing intervals based on the target frontmost bundle ID.
/// Remote desktop, screen sharing, and VM clients forward modifiers from their
/// own event stream and can drop or turn bare `"v"` into literal text if sent
/// too fast, so they keep `remoteGap` (`15ms`); local native/browser apps use
/// `localGap` (`3ms`).
public enum ShortcutPacer {
    public static let localGap: TimeInterval = 0.003
    public static let localReturnGap: TimeInterval = 0.002
    public static let remoteGap: TimeInterval = 0.015

    private static let remoteControlClients: [String] = [
        "com.microsoft.rdc.macos",
        "com.microsoft.windowsapp",
        "com.apple.screensharing",
        "com.philandro.anydesk",
        "com.amazon.workspaces",
    ]

    private static let remoteControlPrefixes: [String] = [
        "com.vmware.",
        "com.omnissa.",
        "com.parallels.",
        "com.utmapp.",
        "org.virtualbox.",
        "com.citrix.",
        "com.p5sys.jump.",
        "com.edovia.screens",
        "com.realvnc.",
        "com.teamviewer.",
        "tv.parsec.",
        "com.lemonmojo.royaltsx",
        "com.devolutions.",
        "com.splashtop.",
        "com.moonlight-stream.",
    ]

    public static func isRemoteControlClient(_ bundleID: String) -> Bool {
        let lower = bundleID.lowercased()
        if remoteControlClients.contains(lower) {
            return true
        }
        return remoteControlPrefixes.contains { lower.hasPrefix($0) }
    }

    public static func shortcutGap(bundleID: String?) -> TimeInterval {
        guard let bundleID, !bundleID.isEmpty, !isRemoteControlClient(bundleID) else {
            return remoteGap
        }
        return localGap
    }

    public static func returnGap(bundleID: String?) -> TimeInterval {
        guard let bundleID, !bundleID.isEmpty, !isRemoteControlClient(bundleID) else {
            return remoteGap
        }
        return localReturnGap
    }
}
