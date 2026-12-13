import AppKit
import SwiftUI

@main
struct DedubApp: App {
    @StateObject private var core = CoreBridge()

    var body: some Scene {
        MenuBarExtra {
            MenuContent()
                .environmentObject(core)
        } label: {
            Image(systemName: core.listening ? "mic.fill" : "mic")
        }
        .menuBarExtraStyle(.menu)

        Window("Dedub overlay", id: "overlay") {
            OverlayView()
                .environmentObject(core)
        }
        .windowStyle(.hiddenTitleBar)
        .defaultPosition(.bottom)
        .defaultSize(width: 520, height: 190)
    }
}

private struct MenuContent: View {
    @EnvironmentObject var core: CoreBridge
    @Environment(\.openWindow) private var openWindow

    var body: some View {
        Button {
            openWindow(id: "overlay")
            core.toggle()
        } label: {
            Text(core.listening ? "Stop dictation" : "Start dictation")
        }
        Button("Show overlay") {
            openWindow(id: "overlay")
        }
        Divider()
        Button("Quit Dedub") {
            NSApplication.shared.terminate(nil)
        }
    }
}