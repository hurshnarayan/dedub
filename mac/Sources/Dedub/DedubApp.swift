import AppKit
import SwiftUI

@main
struct DedubApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate

    var body: some Scene {
        Settings { EmptyView() }
    }
}

/// Menu bar app: the delegate creates CoreBridge, which installs the
/// status item, the overlay panel, and the hotkey monitors. A SwiftUI
/// `MenuBarExtra` menu was tried first, but its buttons fired no actions,
/// so the menu is plain AppKit.
final class AppDelegate: NSObject, NSApplicationDelegate {
    private var core: CoreBridge?

    func applicationDidFinishLaunching(_ notification: Notification) {
        // Menu bar only: no Dock icon, no main window.
        NSApp.setActivationPolicy(.accessory)
        core = CoreBridge()
    }
}