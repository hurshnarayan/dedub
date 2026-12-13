import AppKit
import SwiftUI

struct OverlayView: View {
    @EnvironmentObject var core: CoreBridge

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 8) {
                Circle()
                    .fill(core.listening ? Color.green : Color.secondary)
                    .frame(width: 8, height: 8)
                Text(core.listening ? "Listening…" : "Idle")
                    .font(.headline)
                Spacer()
                Text(core.status)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            Text(core.liveText.isEmpty ? "Speak — your words land here." : core.liveText)
                .font(.title3)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(12)
                .background(
                    RoundedRectangle(cornerRadius: 12)
                        .fill(Color(nsColor: .textBackgroundColor).opacity(0.6))
                )
            Button(core.listening ? "Stop" : "Start") {
                core.toggle()
            }
            .keyboardShortcut(.defaultAction)
            Spacer()
        }
        .padding(20)
    }
}