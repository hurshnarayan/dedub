import AppKit
import DedubKit
import ServiceManagement
import SwiftUI
import UniformTypeIdentifiers

enum SettingsPane: String, CaseIterable, Identifiable {
    case general = "General"
    case output = "Output"
    case history = "History"
    case packs = "Languages"
    case labs = "Labs"

    var id: String { rawValue }

    var icon: String {
        switch self {
        case .general: return "slider.horizontal.3"
        case .output: return "list.bullet.rectangle"
        case .history: return "clock.arrow.circlepath"
        case .packs: return "globe"
        case .labs: return "flask"
        }
    }
}

private enum LabsTab: String, CaseIterable, Identifiable {
    case discover = "Discover"
    case enabled = "Enabled"
    var id: String { rawValue }
}

private enum ActivePopover: Hashable {
    case shortcutMode
    case language
    case myLanguages
    case modelQuality
    case microphone
    case cleanupEngine
}

private enum Palette {
    static let sidebarBg = Color(red: 0.028, green: 0.028, blue: 0.032)
    static let canvasBg = Color(red: 0.051, green: 0.051, blue: 0.059)
    static let cardBg = Color(red: 0.078, green: 0.078, blue: 0.090)
    static let modalBg = Color(red: 0.072, green: 0.072, blue: 0.084)
    static let keycapBg = Color(red: 0.130, green: 0.130, blue: 0.148)
    static let selectionBg = Color(red: 0.135, green: 0.135, blue: 0.150)
    static let hoverBg = Color.white.opacity(0.055)
    static let border = Color.white.opacity(0.09)
    static let borderStrong = Color.white.opacity(0.14)
    static let divider = Color.white.opacity(0.065)
    static let textPrimary = Color(red: 0.945, green: 0.945, blue: 0.965)
    static let textMuted = Color(red: 0.56, green: 0.56, blue: 0.60)
    static let accentBlue = Color(red: 0.38, green: 0.62, blue: 1.0)
}

private struct PopoverFramesKey: PreferenceKey {
    static var defaultValue: [ActivePopover: CGRect] = [:]
    static func reduce(value: inout [ActivePopover: CGRect], nextValue: () -> [ActivePopover: CGRect]) {
        value.merge(nextValue()) { _, new in new }
    }
}

private struct OpenPopoverRectKey: PreferenceKey {
    static var defaultValue: CGRect = .zero
    static func reduce(value: inout CGRect, nextValue: () -> CGRect) {
        let next = nextValue()
        if next != .zero { value = next }
    }
}

struct SettingsView: View {
    @EnvironmentObject var core: CoreBridge
    @State private var selectedPane: SettingsPane = .general
    @State private var labsTab: LabsTab = .discover
    @State private var activePopover: ActivePopover?
    @State private var popoverShown = false
    @State private var popoverToken = 0
    @State private var popoverFrames: [ActivePopover: CGRect] = [:]
    @State private var openPopoverRect: CGRect = .zero
    @State private var showVocabulary = false
    @State private var vocabShown = false
    @State private var vocabToken = 0
    @State private var clearHistoryArmed = false
    @Namespace private var navNamespace

    var body: some View {
        ZStack {
            HStack(spacing: 0) {
                sidebar
                    .frame(width: 200)
                    .background(Palette.sidebarBg)
                    .animation(.spring(duration: 0.22, bounce: 0.0), value: selectedPane)
                Rectangle()
                    .fill(Palette.border)
                    .frame(width: 1)
                detailPane
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(Palette.canvasBg)
            }

            if let popover = activePopover, let rect = popoverFrames[popover] {
                ZStack(alignment: .topLeading) {
                    Color.clear
                        .allowsHitTesting(false)

                    popoverContent(for: popover)
                        .background(
                            GeometryReader { proxy in
                                Color.clear.preference(
                                    key: OpenPopoverRectKey.self,
                                    value: proxy.frame(in: .named("settingsRoot"))
                                )
                            }
                        )
                        .scaleEffect(popoverShown ? 1.0 : 0.86, anchor: .topTrailing)
                        .offset(
                            x: max(16, rect.maxX - popoverWidth(for: popover)),
                            y: max(16, rect.minY - 6) + (popoverShown ? 0 : -6)
                        )
                        .opacity(popoverShown ? 1 : 0)
                        .blur(radius: popoverShown ? 0 : 2.5)
                        .allowsHitTesting(popoverShown)
                }
                .ignoresSafeArea(.container, edges: .top)
                .zIndex(20)
            }

            if showVocabulary {
                Color.black.opacity(vocabShown ? 0.50 : 0)
                    .ignoresSafeArea()
                    .onTapGesture { closeVocabulary() }
                    .allowsHitTesting(vocabShown)
                    .zIndex(30)

                VocabularyModal(
                    words: core.customVocabulary,
                    onSave: { words in
                        core.updateVocabulary(words)
                        closeVocabulary()
                    },
                    onClose: { closeVocabulary() }
                )
                .scaleEffect(vocabShown ? 1.0 : 0.94, anchor: .center)
                .opacity(vocabShown ? 1 : 0)
                .blur(radius: vocabShown ? 0 : 2)
                .allowsHitTesting(vocabShown)
                .zIndex(31)
            }
        }
        .background(
            OutsideClickWatcher(
                enabled: activePopover != nil,
                insideRects: {
                    var rects = [openPopoverRect]
                    if let pop = activePopover, let trig = popoverFrames[pop] {
                        rects.append(trig)
                    }
                    return rects
                },
                onOutsideClick: { closePopover() }
            )
            .allowsHitTesting(false)
        )
        .coordinateSpace(name: "settingsRoot")
        .onPreferenceChange(PopoverFramesKey.self) { frames in
            if frames != popoverFrames {
                popoverFrames = frames
            }
        }
        .onPreferenceChange(OpenPopoverRectKey.self) { rect in
            if rect != openPopoverRect {
                openPopoverRect = rect
            }
        }
        .onExitCommand {
            if showVocabulary {
                closeVocabulary()
            } else if activePopover != nil {
                closePopover()
            }
        }
#if DEDUB_EXPERIMENTAL
        .onAppear {
            if let req = core.requestedSettingsPane {
                selectedPane = req
                core.requestedSettingsPane = nil
            }
        }
        .onChange(of: core.requestedSettingsPane) { _, req in
            if let req {
                selectedPane = req
                core.requestedSettingsPane = nil
            }
        }
#endif
        .ignoresSafeArea(.container, edges: .top)
        .preferredColorScheme(.dark)
    }

    private func popoverWidth(for popover: ActivePopover) -> CGFloat {
        switch popover {
        case .shortcutMode: return 240
        case .language: return 260
        case .myLanguages: return 260
        case .modelQuality: return 290
        case .microphone: return 290
        case .cleanupEngine: return 320
        }
    }

    @ViewBuilder
    private func popoverContent(for popover: ActivePopover) -> some View {
        switch popover {
        case .shortcutMode:
            GlassPopoverShell(width: 240) {
                ForEach(ShortcutMode.allCases) { mode in
                    PopoverRow(
                        title: mode.title,
                        subtitle: mode == .toggle ? "Press to start and stop" : "Hold while speaking",
                        selected: core.shortcutMode == mode
                    ) {
                        core.setShortcutMode(mode)
                        closePopover()
                    }
                }
            }
        case .language:
            GlassPopoverShell(width: 260) {
                PopoverRow(
                    title: "Auto (Detect)",
                    subtitle: "Picks from My languages",
                    selected: core.selectedLanguage == "auto"
                ) {
                    core.selectLanguage("auto")
                    closePopover()
                }
                Rectangle()
                    .fill(Palette.divider)
                    .frame(height: 1)
                    .padding(.vertical, 4)
                ForEach(core.availablePacks) { pack in
                    PopoverRow(
                        title: pack.displayName,
                        subtitle: nil,
                        selected: core.selectedLanguage == pack.language
                    ) {
                        core.selectLanguage(pack.language)
                        closePopover()
                    }
                }
            }
        case .myLanguages:
            GlassPopoverShell(width: 260) {
                ScrollView(.vertical, showsIndicators: false) {
                    VStack(alignment: .leading, spacing: 2) {
                        ForEach(SpokenLanguageCatalog.all) { lang in
                            let selected = core.allowedLanguages.contains(lang.code)
                            PopoverRow(
                                title: lang.name,
                                subtitle: nil,
                                selected: selected
                            ) {
                                core.toggleAllowedLanguage(lang.code)
                            }
                        }
                    }
                    .background(NoScrollBars())
                }
                .scrollIndicators(.hidden)
                .frame(maxHeight: 280)
            }
        case .modelQuality:
            GlassPopoverShell(width: 290) {
                ForEach(ModelQualityMode.allCases) { mode in
                    PopoverRow(
                        title: mode.title,
                        subtitle: mode.subtitle,
                        selected: core.modelQualityMode == mode
                    ) {
                        core.setModelQualityMode(mode)
                        closePopover()
                    }
                }
            }
        case .microphone:
            GlassPopoverShell(width: 290) {
                PopoverRow(
                    title: "System Default",
                    subtitle: core.systemDefaultMicName,
                    selected: core.selectedDeviceUID == nil
                ) {
                    core.selectInputDevice(uid: nil)
                    closePopover()
                }
                if !core.availableInputDevices.isEmpty {
                    Rectangle()
                        .fill(Palette.divider)
                        .frame(height: 1)
                        .padding(.vertical, 4)
                    ForEach(core.availableInputDevices, id: \.uid) { dev in
                        PopoverRow(
                            title: dev.name,
                            subtitle: dev.builtIn ? "Built-in" : nil,
                            selected: core.selectedDeviceUID == dev.uid
                        ) {
                            core.selectInputDevice(uid: dev.uid)
                            closePopover()
                        }
                    }
                }
            }
        case .cleanupEngine:
            GlassPopoverShell(width: 320) {
                ForEach(CleanupEngine.allCases) { engine in
                    let disabled = (engine == .smartLocal && !core.smartCleanupAvailable) ||
                        (engine == .appleIntelligence && !core.appleCleanupAvailable)
                    PopoverRow(
                        title: engine.title,
                        subtitle: engine.subtitle,
                        selected: core.cleanupEngine == engine
                    ) {
                        if !disabled {
                            core.setCleanupEngine(engine)
                            closePopover()
                        }
                    }
                    .opacity(disabled ? 0.45 : 1.0)
                }
            }
        }
    }

    private func togglePopover(_ popover: ActivePopover) {
        if activePopover == popover && popoverShown {
            closePopover()
            return
        }
        popoverToken += 1
        let token = popoverToken
        popoverShown = false
        activePopover = popover
        DispatchQueue.main.async {
            guard self.popoverToken == token else { return }
            withAnimation(.spring(duration: 0.24, bounce: 0.08)) {
                self.popoverShown = true
            }
        }
    }

    private func closePopover() {
        guard activePopover != nil else { return }
        popoverToken += 1
        let token = popoverToken
        withAnimation(.spring(duration: 0.16, bounce: 0.0)) {
            popoverShown = false
        }
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.17) {
            guard self.popoverToken == token else { return }
            self.activePopover = nil
        }
    }

    private func openVocabulary() {
        if activePopover != nil { closePopover() }
        vocabToken += 1
        let token = vocabToken
        vocabShown = false
        showVocabulary = true
        DispatchQueue.main.async {
            guard self.vocabToken == token else { return }
            withAnimation(.spring(duration: 0.24, bounce: 0.04)) {
                self.vocabShown = true
            }
        }
    }

    private func closeVocabulary() {
        guard showVocabulary else { return }
        vocabToken += 1
        let token = vocabToken
        withAnimation(.spring(duration: 0.17, bounce: 0.0)) {
            vocabShown = false
        }
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.18) {
            guard self.vocabToken == token else { return }
            self.showVocabulary = false
        }
    }

    private var sidebar: some View {
        VStack(alignment: .leading, spacing: 2) {
            WindowDragArea()
                .frame(height: 40)
            ForEach(SettingsPane.allCases) { pane in
                SidebarRow(
                    pane: pane,
                    selected: selectedPane == pane,
                    namespace: navNamespace
                ) {
                    if activePopover != nil { closePopover() }
                    selectedPane = pane
                }
            }
            Spacer()
            VStack(alignment: .leading, spacing: 2) {
                Text("Dedub \(core.displayVersion)")
                    .font(.system(size: 11.5))
                    .foregroundStyle(Palette.textMuted)
                if !core.isCoreConnected {
                    Text("Loading speech models…")
                        .font(.system(size: 11))
                        .foregroundStyle(Palette.textMuted.opacity(0.75))
                }
            }
            .padding(.horizontal, 10)
            .padding(.bottom, 12)
        }
        .padding(.horizontal, 8)
    }

    @ViewBuilder
    private var detailPane: some View {
        VStack(spacing: 0) {
            paneHeader
            Rectangle()
                .fill(Palette.border)
                .frame(height: 1)
            if selectedPane == .history {
                HistoryPane()
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView(showsIndicators: false) {
                    VStack(alignment: .leading, spacing: 24) {
                        switch selectedPane {
                        case .general:
                            GeneralPane(
                                activePopover: popoverShown ? activePopover : nil,
                                onTogglePopover: togglePopover,
                                onOpenVocabulary: openVocabulary
                            )
                        case .output:
                            OutputPane(
                                activePopover: popoverShown ? activePopover : nil,
                                onTogglePopover: togglePopover,
                                onOpenVocabulary: openVocabulary
                            )
                        case .history:
                            EmptyView()
                        case .packs:
                            LanguagesPane()
                        case .labs:
                            LabsPane(tab: labsTab)
                        }
                    }
                    .padding(.horizontal, 24)
                    .padding(.vertical, 22)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(NoScrollBars())
                }
                .scrollIndicators(.hidden)
            }
        }
    }

    private var paneHeader: some View {
        ZStack {
            WindowDragArea()
            HStack(spacing: 14) {
                Text(selectedPane.rawValue)
                    .font(.system(size: 18, weight: .semibold))
                    .foregroundStyle(Palette.textPrimary)
                if selectedPane == .labs {
                    GlassSegmentedTabs(selection: $labsTab)
                }
                Spacer()
                if selectedPane == .packs {
                    GlassActionButton(
                        core.evalRunning ? "Checking…" : "Check Accuracy",
                        disabled: core.evalRunning
                    ) {
                        core.runEval()
                    }
                } else if selectedPane == .history && !core.history.entries.isEmpty {
                    if clearHistoryArmed {
                        Button("Cancel") {
                            withAnimation(.spring(duration: 0.2, bounce: 0.0)) {
                                clearHistoryArmed = false
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.small)
                        Button("Confirm clear") {
                            core.history.clear()
                            withAnimation(.spring(duration: 0.2, bounce: 0.0)) {
                                clearHistoryArmed = false
                            }
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(.red)
                        .controlSize(.small)
                    } else {
                        Button("Clear all…") {
                            withAnimation(.spring(duration: 0.2, bounce: 0.0)) {
                                clearHistoryArmed = true
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.small)
                    }
                }
            }
            .padding(.horizontal, 24)
        }
        .frame(height: 56)
    }
}

private struct SidebarRow: View {
    let pane: SettingsPane
    let selected: Bool
    let namespace: Namespace.ID
    let action: () -> Void
    @State private var hovered = false

    var body: some View {
        Button(action: action) {
            HStack(spacing: 10) {
                Image(systemName: pane.icon)
                    .font(.system(size: 13.5, weight: .regular))
                    .frame(width: 18)
                    .foregroundStyle(selected ? Palette.textPrimary : Palette.textMuted)
                Text(pane.rawValue)
                    .font(.system(size: 13.5, weight: selected ? .medium : .regular))
                    .foregroundStyle(selected ? Palette.textPrimary : Palette.textMuted)
                Spacer()
            }
            .padding(.horizontal, 10)
            .frame(height: 32)
            .background {
                if selected {
                    RoundedRectangle(cornerRadius: 7, style: .continuous)
                        .fill(Palette.selectionBg)
                        .matchedGeometryEffect(id: "activeNav", in: namespace)
                } else if hovered {
                    RoundedRectangle(cornerRadius: 7, style: .continuous)
                        .fill(Palette.hoverBg)
                }
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovered = $0 }
    }
}

// MARK: - General

private struct GeneralPane: View {
    @EnvironmentObject var core: CoreBridge
    let activePopover: ActivePopover?
    let onTogglePopover: (ActivePopover) -> Void
    let onOpenVocabulary: () -> Void
    @State private var showAdvanced = false
    @State private var loginStatusNote: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            if core.permissions.anyWarning {
                SectionBlock(title: "Permissions needed") {
                    SettingsCard {
                        let showMic = !core.permissions.microphone.isReady
                        let showAx = !core.permissions.accessibility.isReady
                        if showMic {
                            PermissionSettingRow(
                                kind: .microphone,
                                state: core.permissions.microphone
                            ) {
                                core.permissions.request(.microphone)
                            }
                        }
                        if showMic && showAx {
                            CardDivider()
                        }
                        if showAx {
                            PermissionSettingRow(
                                kind: .accessibility,
                                state: core.permissions.accessibility,
                                isAdHocBundle: core.permissions.isAdHocBundle
                            ) {
                                core.permissions.request(.accessibility)
                            }
                        }
                    }
                }
                .transition(.opacity.combined(with: .move(edge: .top)))
            }

            SettingsCard {
                SettingsRow(icon: "keyboard", title: "Shortcut") {
                    HStack(spacing: 4) {
                        KeycapBadge(label: "⌘")
                        KeycapBadge(label: "⌃")
                        KeycapBadge(label: "A")
                    }
                }
                CardDivider()
                SettingsRow(icon: "hand.raised", title: "Shortcut mode") {
                    ValueDisclosureButton(
                        text: core.shortcutMode.title,
                        hiddenWhileOpen: activePopover == .shortcutMode
                    ) {
                        onTogglePopover(.shortcutMode)
                    }
                    .anchorFrame(for: .shortcutMode)
                }
                CardDivider()
                SettingsRow(icon: "waveform", title: "Language") {
                    ValueDisclosureButton(
                        text: activeLanguageLabel,
                        hiddenWhileOpen: activePopover == .language
                    ) {
                        onTogglePopover(.language)
                    }
                    .anchorFrame(for: .language)
                }
                CardDivider()
                VStack(spacing: 0) {
                    SettingsRow(
                        icon: "globe",
                        title: "My languages",
                        description: "Auto only picks from languages you speak (select 2-3 to prevent wrong guesses)"
                    ) {
                        ValueDisclosureButton(
                            text: core.allowedLanguagesSummary,
                            hiddenWhileOpen: activePopover == .myLanguages
                        ) {
                            onTogglePopover(.myLanguages)
                        }
                        .anchorFrame(for: .myLanguages)
                    }
                    if core.selectedLanguage != "auto" {
                        PermissionInlineCallout(
                            message: "Language is locked to \(activeLanguageLabel). Turn on Auto to switch between \(core.allowedLanguagesSummary).",
                            buttonTitle: "Use Auto"
                        ) {
                            core.selectLanguage("auto")
                        }
                    }
                }
                CardDivider()
                SettingsRow(
                    icon: "cpu",
                    title: "Speech model",
                    description: core.hardwareSummary.isEmpty
                        ? core.activeModelName
                        : "\(core.activeModelName) · \(core.hardwareSummary)"
                ) {
                    ValueDisclosureButton(
                        text: core.modelQualityMode.title,
                        hiddenWhileOpen: activePopover == .modelQuality
                    ) {
                        onTogglePopover(.modelQuality)
                    }
                    .anchorFrame(for: .modelQuality)
                }
                CardDivider()
                SettingsRow(icon: "character.book.closed", title: "Vocabulary") {
                    ValueDisclosureButton(
                        text: core.customVocabulary.isEmpty
                            ? "None"
                            : "\(core.customVocabulary.count) words",
                        hiddenWhileOpen: false
                    ) {
                        onOpenVocabulary()
                    }
                }
                CardDivider()
                SettingsRow(icon: "mic", title: "Microphone") {
                    Button {
                        onTogglePopover(.microphone)
                    } label: {
                        HStack(spacing: 6) {
                            Image(systemName: "waveform.path")
                                .font(.system(size: 11))
                            Text(core.activeMicName)
                                .font(.system(size: 12.5, weight: .medium))
                                .lineLimit(1)
                            Image(systemName: "chevron.down")
                                .font(.system(size: 9.5, weight: .medium))
                                .foregroundStyle(Palette.textMuted)
                        }
                        .foregroundStyle(Palette.textPrimary)
                        .padding(.horizontal, 10)
                        .padding(.vertical, 5)
                        .background(
                            RoundedRectangle(cornerRadius: 6, style: .continuous)
                                .fill(Palette.keycapBg)
                                .overlay(
                                    RoundedRectangle(cornerRadius: 6, style: .continuous)
                                        .strokeBorder(Palette.border, lineWidth: 1)
                                )
                        )
                    }
                    .buttonStyle(.plain)
                    .opacity(activePopover == .microphone ? 0 : 1)
                    .anchorFrame(for: .microphone)
                }
                CardDivider()
                SettingsRow(
                    icon: "bolt",
                    title: "Turn off the mic when not dictating",
                    description: core.releaseMicWhenIdle
                        ? "The mic opens only while you dictate. The first moment can be clipped."
                        : "The mic stays ready so dictation starts instantly; your system shows it in use"
                ) {
                    CapsuleSwitch(isOn: $core.releaseMicWhenIdle)
                }
                CardDivider()
                SettingsRow(
                    icon: "power",
                    title: "Launch at login",
                    description: loginStatusNote
                ) {
                    CapsuleSwitch(isOn: Binding(
                        get: { SMAppService.mainApp.status == .enabled },
                        set: { enabled in
                            do {
                                if enabled {
                                    try SMAppService.mainApp.register()
                                } else {
                                    try SMAppService.mainApp.unregister()
                                }
                                loginStatusNote = nil
                            } catch {
                                loginStatusNote = "Available when packaged as Dedub.app"
                            }
                        }
                    ))
                }
            }

            Button {
                withAnimation(.spring(duration: 0.26, bounce: 0.0)) {
                    showAdvanced.toggle()
                }
            } label: {
                HStack(spacing: 6) {
                    Text("Advanced")
                        .font(.system(size: 12.5, weight: .medium))
                    Image(systemName: "arrowtriangle.right.fill")
                        .font(.system(size: 7.5))
                        .rotationEffect(.degrees(showAdvanced ? 90 : 0))
                }
                .foregroundStyle(Palette.textMuted)
                .padding(.leading, 16)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            FoldingSlot(isOpen: showAdvanced) {
                SettingsCard {
                    SettingsRow(
                        icon: "sparkles",
                        title: "Pointer halo",
                        description: "Shows glowing rotating hexagons near your pointer while listening"
                    ) {
                        CapsuleSwitch(isOn: $core.cursorHaloEnabled)
                    }
                    CardDivider()
                    SettingsRow(
                        icon: "capsule",
                        title: "Floating capsule",
                        description: "Shows live words at the bottom of your screen while you speak"
                    ) {
                        CapsuleSwitch(isOn: $core.overlayPillEnabled)
                    }
                    CardDivider()
                    SettingsRow(
                        icon: "eye",
                        title: "Preview overlay",
                        description: "Briefly test how the capsule and pointer halo look on screen"
                    ) {
                        Button("Show") {
                            core.showOverlay()
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.small)
                    }
                }
            }
        }
    }

    private var activeLanguageLabel: String {
        if core.selectedLanguage == "auto" {
            if !core.lastDetectedLanguage.isEmpty {
                return "Auto · \(SpokenLanguageCatalog.name(for: core.lastDetectedLanguage))"
            }
            return "Auto (Detect)"
        }
        if let pack = core.availablePacks.first(where: { $0.language == core.selectedLanguage }) {
            return pack.displayName
        }
        return core.selectedLanguage
    }
}

private extension View {
    func anchorFrame(for popover: ActivePopover) -> some View {
        background(
            GeometryReader { proxy in
                Color.clear.preference(
                    key: PopoverFramesKey.self,
                    value: [popover: proxy.frame(in: .named("settingsRoot"))]
                )
            }
        )
    }
}

// MARK: - Glassy Popovers & Vocabulary Modal

private struct GlassPopoverShell<Content: View>: View {
    let width: CGFloat
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            content
        }
        .padding(6)
        .frame(width: width, alignment: .topLeading)
        .background(
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .fill(.ultraThinMaterial)
                .overlay(
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .fill(Palette.modalBg.opacity(0.76))
                )
                .overlay(
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .strokeBorder(Palette.borderStrong, lineWidth: 1)
                )
        )
        .shadow(color: .black.opacity(0.55), radius: 24, y: 10)
    }
}

private struct PopoverRow: View {
    let title: String
    let subtitle: String?
    let selected: Bool
    let action: () -> Void
    @State private var hovered = false

    var body: some View {
        Button(action: action) {
            HStack(spacing: 8) {
                Image(systemName: "checkmark")
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundStyle(Palette.accentBlue)
                    .opacity(selected ? 1 : 0)
                    .frame(width: 14)
                VStack(alignment: .leading, spacing: 1) {
                    Text(title)
                        .font(.system(size: 13))
                        .foregroundStyle(Palette.textPrimary)
                        .lineLimit(1)
                    if let subtitle, !subtitle.isEmpty {
                        Text(subtitle)
                            .font(.system(size: 11))
                            .foregroundStyle(Palette.textMuted)
                            .lineLimit(1)
                    }
                }
                Spacer()
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
            .background(
                RoundedRectangle(cornerRadius: 6, style: .continuous)
                    .fill(hovered ? Palette.hoverBg : .clear)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovered = $0 }
    }
}

private struct VocabularyModal: View {
    @State private var text: String
    let onSave: ([String]) -> Void
    let onClose: () -> Void

    init(words: [String], onSave: @escaping ([String]) -> Void, onClose: @escaping () -> Void) {
        self._text = State(initialValue: words.joined(separator: "\n"))
        self.onSave = onSave
        self.onClose = onClose
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Vocabulary")
                .font(.system(size: 17, weight: .semibold))
                .foregroundStyle(Palette.textPrimary)
            Text("Add names, brand spellings, or terms you say often (one per line or separated by commas).")
                .font(.system(size: 12.5))
                .foregroundStyle(Palette.textMuted)
            CleanTextEditor(text: $text)
                .frame(height: 180)
                .background(
                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                        .fill(Palette.cardBg)
                        .overlay(
                            RoundedRectangle(cornerRadius: 8, style: .continuous)
                                .strokeBorder(Palette.border, lineWidth: 1)
                        )
                )
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel", action: onClose)
                    .buttonStyle(.bordered)
                Button("Save") {
                    let parsed = text
                        .components(separatedBy: CharacterSet(charactersIn: "\n,"))
                        .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
                        .filter { !$0.isEmpty }
                    onSave(parsed)
                }
                .buttonStyle(.borderedProminent)
            }
        }
        .padding(22)
        .frame(width: 480)
        .background(
            RoundedRectangle(cornerRadius: 14, style: .continuous)
                .fill(.ultraThinMaterial)
                .overlay(
                    RoundedRectangle(cornerRadius: 14, style: .continuous)
                        .fill(Palette.modalBg.opacity(0.84))
                )
                .overlay(
                    RoundedRectangle(cornerRadius: 14, style: .continuous)
                        .strokeBorder(Palette.borderStrong, lineWidth: 1)
                )
        )
        .shadow(color: .black.opacity(0.6), radius: 32, y: 14)
    }
}

private struct CleanTextEditor: NSViewRepresentable {
    @Binding var text: String

    func makeCoordinator() -> Coordinator { Coordinator(text: $text) }

    func makeNSView(context: Context) -> NSScrollView {
        let scroll = NSScrollView()
        NoScrollBars.silence(scroll)
        scroll.drawsBackground = false
        scroll.borderType = .noBorder

        let tv = NSTextView()
        tv.delegate = context.coordinator
        tv.isEditable = true
        tv.isSelectable = true
        tv.isRichText = false
        tv.allowsUndo = true
        tv.drawsBackground = false
        tv.font = .systemFont(ofSize: 13)
        tv.textColor = NSColor(red: 0.945, green: 0.945, blue: 0.965, alpha: 1.0)
        tv.insertionPointColor = .white
        tv.textContainerInset = NSSize(width: 8, height: 10)
        tv.isVerticallyResizable = true
        tv.isHorizontallyResizable = false
        tv.autoresizingMask = [.width]
        tv.textContainer?.widthTracksTextView = true
        tv.string = text

        scroll.documentView = tv
        return scroll
    }

    func updateNSView(_ scroll: NSScrollView, context: Context) {
        NoScrollBars.silence(scroll)
        guard let tv = scroll.documentView as? NSTextView, tv.string != text else { return }
        tv.string = text
    }

    final class Coordinator: NSObject, NSTextViewDelegate {
        @Binding var text: String
        init(text: Binding<String>) { self._text = text }
        func textDidChange(_ notification: Notification) {
            guard let tv = notification.object as? NSTextView else { return }
            text = tv.string
        }
    }
}

// MARK: - Output

private struct OutputPane: View {
    @EnvironmentObject var core: CoreBridge
    let activePopover: ActivePopover?
    let onTogglePopover: (ActivePopover) -> Void
    let onOpenVocabulary: () -> Void
    @State private var trialInput = "um tell de dub about stormy seas, uh"

    private var autoPasteDescription: String {
        if !core.autoPasteEnabled {
            return "Copies finished text to the clipboard so you can paste manually"
        }
        switch core.permissions.accessibility {
        case .ready:
            return "Inserts finished text wherever your cursor is; copies to clipboard if paste access is off"
        case .needsRestart:
            return "Accessibility is on, restart Dedub once so auto-paste keystrokes work"
        case .waiting, .stale:
            return "Waiting for Accessibility permission in System Settings; copies to clipboard until granted"
        case .needsRequest, .needsSettings:
            return "Needs Accessibility permission to paste; copies to clipboard until allowed"
        }
    }

    private var previewResult: String {
        TextPreview.apply(
            trialInput,
            stripFillers: core.stripFillersEnabled,
            vocabulary: core.customVocabulary
        )
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            SectionBlock(title: "Cleanup") {
                SettingsCard {
                    SettingsRow(
                        icon: "eraser",
                        title: "Clean up what I say",
                        description: core.cleanupEnabled
                            ? "Active mode: \(core.cleanupEngine.title)"
                            : "Cleanup is off; raw speech recognition output is delivered unchanged"
                    ) {
                        CapsuleSwitch(isOn: $core.cleanupEnabled)
                    }
                    CardDivider()
                    SettingsRow(
                        icon: "wand.and.stars",
                        title: "Cleanup mode",
                        description: core.cleanupEngine.subtitle
                    ) {
                        ValueDisclosureButton(
                            text: core.cleanupEngine.title,
                            hiddenWhileOpen: activePopover == .cleanupEngine
                        ) {
                            onTogglePopover(.cleanupEngine)
                        }
                        .anchorFrame(for: .cleanupEngine)
                    }
                    if core.cleanupEngine == .deterministic || core.cleanupEngine == .appleIntelligence {
                        CardDivider()
                        SettingsRow(
                            icon: "text.badge.minus",
                            title: "Remove filler words",
                            description: "Strips ums, uhs, and verbal pauses in deterministic cleanup"
                        ) {
                            CapsuleSwitch(isOn: $core.stripFillersEnabled)
                        }
                    }
#if DEDUB_EXPERIMENTAL
                    CardDivider()
                    SettingsRow(
                        icon: "doc.text.magnifyingglass",
                        title: "Collect local feedback diagnostics",
                        description: core.cleanupDiagnosticsEnabled
                            ? "Opt-in local log active (never uploaded); review or export under History and Labs"
                            : "Off by default; enable to record raw, cleaned, and reviewed pairs locally for future v5"
                    ) {
                        CapsuleSwitch(isOn: $core.cleanupDiagnosticsEnabled)
                    }
#endif
                    CardDivider()
                    SettingsRow(
                        icon: "character.book.closed",
                        title: "Custom words and names",
                        description: core.customVocabulary.isEmpty
                            ? "Teach dedub how to spell your names, brands, and technical terms"
                            : core.customVocabulary.joined(separator: ", ")
                    ) {
                        GlassActionButton(
                            core.customVocabulary.isEmpty ? "Add…" : "Edit…",
                            action: onOpenVocabulary
                        )
                    }
                }
            }

            SectionBlock(title: "Pasting") {
                SettingsCard {
                    VStack(spacing: 0) {
                        SettingsRow(
                            icon: "doc.on.clipboard",
                            title: "Paste into the active app",
                            description: autoPasteDescription
                        ) {
                            CapsuleSwitch(isOn: $core.autoPasteEnabled)
                        }
                        if core.autoPasteEnabled && !core.permissions.accessibility.isReady {
                            PermissionInlineCallout(
                                message: core.permissions.accessibility == .needsRestart
                                    ? "Accessibility is enabled. Restart Dedub once so auto-paste keystrokes work."
                                    : "Accessibility access is needed to paste directly into apps.",
                                buttonTitle: core.permissions.accessibility == .needsRestart ? "Restart Dedub" : "Allow"
                            ) {
                                core.permissions.request(.accessibility)
                            }
                        }
                    }
                    CardDivider()
                    SettingsRow(
                        icon: "arrow.uturn.backward",
                        title: "Keep my previous clipboard",
                        description: "Restores whatever you had copied right after pasting"
                    ) {
                        CapsuleSwitch(isOn: $core.restoreClipboardEnabled)
                    }
                }
            }

            SectionBlock(title: "Try it") {
                SettingsCard {
                    VStack(alignment: .leading, spacing: 10) {
                        TextField("Type a spoken phrase to preview cleanup…", text: $trialInput)
                            .textFieldStyle(.plain)
                            .font(.system(size: 13))
                            .padding(.horizontal, 10)
                            .padding(.vertical, 8)
                            .background(
                                RoundedRectangle(cornerRadius: 6, style: .continuous)
                                    .fill(Color.black.opacity(0.28))
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 6, style: .continuous)
                                            .strokeBorder(Palette.border, lineWidth: 1)
                                    )
                            )
                        HStack(spacing: 8) {
                            Text("Result")
                                .font(.system(size: 11.5, weight: .medium))
                                .foregroundStyle(Palette.textMuted)
                            Text(previewResult.isEmpty ? "Nothing left after cleanup" : previewResult)
                                .font(.system(size: 13))
                                .foregroundStyle(previewResult.isEmpty ? Palette.textMuted : Palette.textPrimary)
                                .textSelection(.enabled)
                        }
                    }
                    .padding(14)
                }
            }
        }
    }
}

// MARK: - History

#if DEDUB_EXPERIMENTAL
private enum HistoryFilter: String, CaseIterable, Identifiable {
    case all = "All dictations"
    case unreviewed = "Unreviewed"
    case needsCorrection = "Needs correction"
    case reviewed = "Reviewed"

    var id: String { rawValue }
}
#endif

private struct HistoryPane: View {
    @EnvironmentObject var core: CoreBridge
    @State private var query = ""
    @State private var selectedID: UUID?
    @State private var deleteArmedID: UUID?
    @State private var copiedDetail = false
#if DEDUB_EXPERIMENTAL
    @State private var filter: HistoryFilter = .all
    @State private var draftRating: FeedbackRating?
    @State private var draftIntent = ""
    @State private var draftCategory: FeedbackCategory?
    @State private var draftAudioApproved = false
    @State private var showComparisonDetails = false
    @State private var feedbackSavedFlash = false
    @State private var activeSound: NSSound?
    @State private var playingSessionID: String?
#endif
    @Namespace private var historyNav

    private var filtered: [DictationEntry] {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
        return core.history.entries.filter { entry in
#if DEDUB_EXPERIMENTAL
            let diag = core.diagnosticEntry(for: entry)
            let rating = diag?.review?.rating
            switch filter {
            case .all:
                break
            case .unreviewed:
                if rating != nil { return false }
            case .needsCorrection:
                if rating != .bad { return false }
            case .reviewed:
                if rating == nil { return false }
            }
#endif
            if q.isEmpty { return true }
            if entry.text.localizedCaseInsensitiveContains(q) || entry.language.localizedCaseInsensitiveContains(q) {
                return true
            }
#if DEDUB_EXPERIMENTAL
            if let diag {
                return diag.rawTranscription.localizedCaseInsensitiveContains(q) ||
                    (diag.review?.intendedOutput?.localizedCaseInsensitiveContains(q) ?? false)
            }
#endif
            return false
        }
    }

    private var selectedEntry: DictationEntry? {
        if let selectedID, let found = filtered.first(where: { $0.id == selectedID }) {
            return found
        }
        return filtered.first
    }

    var body: some View {
        if core.history.entries.isEmpty {
            VStack(spacing: 8) {
                Image(systemName: "clock")
                    .font(.system(size: 26, weight: .light))
                    .foregroundStyle(Palette.textMuted.opacity(0.7))
                Text("No dictations retained yet")
                    .font(.system(size: 14, weight: .medium))
                    .foregroundStyle(Palette.textPrimary)
                Text("Press ⌘ ⌃ A to dictate. Everything you say appears here.")
                    .font(.system(size: 12.5))
                    .foregroundStyle(Palette.textMuted)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            HStack(spacing: 0) {
                listColumn
                    .frame(width: 280)
                Rectangle()
                    .fill(Palette.border)
                    .frame(width: 1)
                detailColumn
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            .onAppear {
#if DEDUB_EXPERIMENTAL
                if let reqID = core.requestedHistoryEntryID {
                    filter = .all
                    query = ""
                    selectedID = reqID
                    core.requestedHistoryEntryID = nil
                } else if selectedID == nil {
                    selectedID = filtered.first?.id
                }
                loadDraft(for: selectedEntry)
#else
                if selectedID == nil {
                    selectedID = filtered.first?.id
                }
#endif
            }
#if DEDUB_EXPERIMENTAL
            .onChange(of: core.requestedHistoryEntryID) { _, reqID in
                if let reqID {
                    filter = .all
                    query = ""
                    selectedID = reqID
                    core.requestedHistoryEntryID = nil
                }
            }
            .onChange(of: selectedEntry?.id) { _, _ in
                loadDraft(for: selectedEntry)
            }
#endif
            .onChange(of: filtered.map(\.id)) { _, ids in
                if let current = selectedID, ids.contains(current) { return }
                selectedID = ids.first
            }
        }
    }

#if DEDUB_EXPERIMENTAL
    private func loadDraft(for entry: DictationEntry?) {
        stopAudioPlayback()
        feedbackSavedFlash = false
        showComparisonDetails = false
        guard let entry else {
            draftRating = nil
            draftIntent = ""
            draftCategory = nil
            draftAudioApproved = false
            return
        }
        let diag = core.diagnosticEntry(for: entry)
        let rev = diag?.review
        draftRating = rev?.rating
        draftIntent = (rev?.intendedOutput?.isEmpty == false) ? (rev?.intendedOutput ?? entry.text) : entry.text
        draftCategory = rev?.failureCategory
        draftAudioApproved = rev?.audioApprovedForExport ?? false
    }

    private func stopAudioPlayback() {
        activeSound?.stop()
        activeSound = nil
        playingSessionID = nil
    }

    private func toggleAudioPlayback(url: URL, sessionID: String) {
        if playingSessionID == sessionID {
            stopAudioPlayback()
            return
        }
        stopAudioPlayback()
        if let snd = NSSound(contentsOf: url, byReference: true) {
            snd.play()
            activeSound = snd
            playingSessionID = sessionID
        }
    }
#endif

    private var listColumn: some View {
        VStack(spacing: 12) {
            HStack(spacing: 6) {
                HStack(spacing: 8) {
                    Image(systemName: "magnifyingglass")
                        .font(.system(size: 12))
                        .foregroundStyle(Palette.textMuted)
                    TextField("Search history", text: $query)
                        .textFieldStyle(.plain)
                        .font(.system(size: 13))
                    if !query.isEmpty {
                        Button {
                            query = ""
                        } label: {
                            Image(systemName: "xmark.circle.fill")
                                .font(.system(size: 12))
                                .foregroundStyle(Palette.textMuted)
                        }
                        .buttonStyle(.plain)
                    }
                }
                .padding(.horizontal, 10)
                .frame(height: 28)
                .background(
                    RoundedRectangle(cornerRadius: 7, style: .continuous)
                        .fill(Palette.cardBg)
                        .overlay(
                            RoundedRectangle(cornerRadius: 7, style: .continuous)
                                .strokeBorder(Palette.border, lineWidth: 1)
                        )
                )

#if DEDUB_EXPERIMENTAL
                Menu {
                    ForEach(HistoryFilter.allCases) { option in
                        Button {
                            filter = option
                        } label: {
                            if filter == option {
                                Label(option.rawValue, systemImage: "checkmark")
                            } else {
                                Text(option.rawValue)
                            }
                        }
                    }
                    let summary = core.previewTrainingExportSummary()
                    if summary.exportedCount > 0 {
                        Divider()
                        Button("Export reviewed (\(summary.exportedCount))…") {
                            exportReviewedWithConsent(core: core)
                        }
                    }
                } label: {
                    Image(systemName: filter == .all ? "line.3.horizontal.decrease.circle" : "line.3.horizontal.decrease.circle.fill")
                        .font(.system(size: 15))
                        .foregroundStyle(filter == .all ? Palette.textMuted : Palette.accentBlue)
                        .frame(width: 28, height: 28)
                        .background(
                            RoundedRectangle(cornerRadius: 7, style: .continuous)
                                .fill(Palette.cardBg)
                                .overlay(
                                    RoundedRectangle(cornerRadius: 7, style: .continuous)
                                        .strokeBorder(Palette.border, lineWidth: 1)
                                )
                        )
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .help(filter == .all ? "Filter dictations" : "Filter: \(filter.rawValue)")
#endif
            }
            .padding(.horizontal, 16)
            .padding(.top, 16)

            if filtered.isEmpty {
                VStack(spacing: 6) {
                    Text("No dictations match")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(Palette.textPrimary)
#if DEDUB_EXPERIMENTAL
                    Text(filter == .all ? "Try another search" : "Try switching the filter or search")
                        .font(.system(size: 12))
                        .foregroundStyle(Palette.textMuted)
#else
                    Text("Try another search")
                        .font(.system(size: 12))
                        .foregroundStyle(Palette.textMuted)
#endif
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView(showsIndicators: false) {
                    LazyVStack(spacing: 2) {
                        ForEach(filtered) { entry in
                            let isSelected = selectedEntry?.id == entry.id
#if DEDUB_EXPERIMENTAL
                            let diag = core.diagnosticEntry(for: entry)
                            HistoryListRow(
                                entry: entry,
                                diagnostic: diag,
                                selected: isSelected,
                                namespace: historyNav,
                                onSelect: {
                                    withAnimation(.spring(duration: 0.20, bounce: 0.0)) {
                                        selectedID = entry.id
                                        deleteArmedID = nil
                                        copiedDetail = false
                                    }
                                }
                            )
#else
                            HistoryListRow(
                                entry: entry,
                                selected: isSelected,
                                namespace: historyNav,
                                onSelect: {
                                    withAnimation(.spring(duration: 0.20, bounce: 0.0)) {
                                        selectedID = entry.id
                                        deleteArmedID = nil
                                        copiedDetail = false
                                    }
                                }
                            )
#endif
                        }
                    }
                    .padding(.horizontal, 12)
                    .padding(.bottom, 16)
                    .background(NoScrollBars())
                }
                .scrollIndicators(.hidden)
            }
        }
    }

    @ViewBuilder
    private var detailColumn: some View {
        if let entry = selectedEntry {
#if DEDUB_EXPERIMENTAL
            let diag = core.diagnosticEntry(for: entry)
#endif
            ScrollView(showsIndicators: false) {
                VStack(alignment: .leading, spacing: 16) {
                    Text(entry.text)
                        .font(.system(size: 14.5))
                        .lineSpacing(5)
                        .foregroundStyle(Palette.textPrimary)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)

#if DEDUB_EXPERIMENTAL
                    // Minimal Good/Bad feedback; Bad reveals correction editor below
                    HStack(spacing: 8) {
                        Button {
                            withAnimation(.easeOut(duration: 0.16)) {
                                draftRating = .good
                            }
                            core.saveFeedback(
                                for: entry,
                                rating: .good,
                                intendedOutput: nil,
                                category: nil,
                                audioApprovedForExport: draftAudioApproved,
                                notes: diag?.review?.notes
                            )
                            feedbackSavedFlash = true
                        } label: {
                            Label("Good", systemImage: draftRating == .good ? "hand.thumbsup.fill" : "hand.thumbsup")
                        }
                        .buttonStyle(.bordered)
                        .tint(draftRating == .good ? .green : nil)
                        .controlSize(.small)

                        Button {
                            if draftIntent.isEmpty { draftIntent = entry.text }
                            withAnimation(.easeOut(duration: 0.16)) {
                                draftRating = .bad
                            }
                            core.saveFeedback(
                                for: entry,
                                rating: .bad,
                                intendedOutput: nil,
                                category: draftCategory,
                                audioApprovedForExport: draftAudioApproved,
                                notes: diag?.review?.notes
                            )
                            feedbackSavedFlash = true
                        } label: {
                            Label("Bad", systemImage: draftRating == .bad ? "hand.thumbsdown.fill" : "hand.thumbsdown")
                        }
                        .buttonStyle(.bordered)
                        .tint(draftRating == .bad ? .orange : nil)
                        .controlSize(.small)

                        if feedbackSavedFlash && draftRating != .bad {
                            Text("Saved")
                                .font(.system(size: 11.5, weight: .medium))
                                .foregroundStyle(.green)
                        }
                        Spacer()
                    }

                    if draftRating == .bad {
                        VStack(alignment: .leading, spacing: 10) {
                            HStack {
                                Text("Intended output")
                                    .font(.system(size: 12, weight: .semibold))
                                    .foregroundStyle(Palette.textPrimary)
                                Spacer()
                                Picker("Issue", selection: $draftCategory) {
                                    Text("Category (optional)").tag(FeedbackCategory?.none)
                                    ForEach(FeedbackCategory.allCases) { cat in
                                        Text(cat.displayName).tag(FeedbackCategory?.some(cat))
                                    }
                                }
                                .labelsHidden()
                                .pickerStyle(.menu)
                                .controlSize(.small)
                                .frame(maxWidth: 210)
                            }

                            TextEditor(text: $draftIntent)
                                .font(.system(size: 13))
                                .frame(minHeight: 72, maxHeight: 140)
                                .padding(6)
                                .background(
                                    RoundedRectangle(cornerRadius: 6, style: .continuous)
                                        .fill(Color.black.opacity(0.24))
                                        .overlay(
                                            RoundedRectangle(cornerRadius: 6, style: .continuous)
                                                .strokeBorder(Palette.border, lineWidth: 1)
                                        )
                                )

                            HStack(spacing: 8) {
                                Button("Save correction") {
                                    core.saveFeedback(
                                        for: entry,
                                        rating: .bad,
                                        intendedOutput: draftIntent,
                                        category: draftCategory,
                                        audioApprovedForExport: draftAudioApproved,
                                        notes: diag?.review?.notes
                                    )
                                    feedbackSavedFlash = true
                                }
                                .buttonStyle(.borderedProminent)
                                .controlSize(.small)
                                .disabled(draftIntent.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)

                                if feedbackSavedFlash {
                                    Text("Saved")
                                        .font(.system(size: 11.5, weight: .medium))
                                        .foregroundStyle(.green)
                                }

                                Spacer()
                            }
                        }
                        .padding(12)
                        .background(
                            RoundedRectangle(cornerRadius: 8, style: .continuous)
                                .fill(Palette.cardBg)
                                .overlay(
                                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                                        .strokeBorder(Palette.border, lineWidth: 1)
                                )
                        )
                        .transition(.opacity.combined(with: .move(edge: .top)))
                    }

                    if let diag {
                        DisclosureGroup("Original, cleaned, and model telemetry", isExpanded: $showComparisonDetails) {
                            VStack(alignment: .leading, spacing: 8) {
                                HistoryComparisonBlock(label: "Raw ASR", text: diag.rawTranscription)
                                if !diag.deterministicTranscription.isEmpty {
                                    HistoryComparisonBlock(label: "Deterministic", text: diag.deterministicTranscription)
                                }
                                if !diag.generatedCleanup.isEmpty {
                                    HistoryComparisonBlock(label: "Generated cleanup", text: diag.generatedCleanup)
                                }
                                if let intended = diag.review?.intendedOutput, !intended.isEmpty {
                                    HistoryComparisonBlock(label: "Saved correction", text: intended)
                                }
                                Divider().opacity(0.35)
                                HistoryFactRow(label: "ASR model", value: diag.asrModel.isEmpty ? "offline" : diag.asrModel)
                                HistoryFactRow(label: "Cleanup mode", value: diag.cleanupMode)
                                HistoryFactRow(
                                    label: "Cleanup model",
                                    value: diag.cleanupQuantization.isEmpty
                                        ? diag.model
                                        : "\(diag.cleanupCheckpoint) (\(diag.cleanupQuantization))"
                                )
                                HistoryFactRow(
                                    label: "Validation",
                                    value: diag.fallbackUsed
                                        ? "Fallback used (\(diag.rejectReasons.isEmpty ? "guard" : diag.rejectReasons.joined(separator: ", ")))"
                                        : "Accepted"
                                )
                                HistoryFactRow(
                                    label: "Latency",
                                    value: String(
                                        format: "ASR %.0f ms, Clean %.0f ms, Val %.1f ms, Total %.0f ms",
                                        diag.asrMS, diag.cleanupMS, diag.validationMS, diag.totalProcessingMS
                                    )
                                )
                                if !diag.appVersion.isEmpty || !diag.buildIdentifier.isEmpty {
                                    HistoryFactRow(label: "Build", value: "\(diag.appVersion) \(diag.buildIdentifier)")
                                }
                            }
                            .padding(.top, 8)
                        }
                        .font(.system(size: 12.5, weight: .medium))
                        .foregroundStyle(Palette.textPrimary)

                        if let rel = diag.audioRelativePath,
                           let audioURL = CleanupDiagnosticLog.resolveAudioURL(relativePath: rel),
                           FileManager.default.fileExists(atPath: audioURL.path) {
                            HStack(spacing: 8) {
                                Button {
                                    toggleAudioPlayback(url: audioURL, sessionID: diag.sessionId)
                                } label: {
                                    Label(
                                        playingSessionID == diag.sessionId ? "Stop audio" : "Play audio",
                                        systemImage: playingSessionID == diag.sessionId ? "stop.fill" : "play.fill"
                                    )
                                }
                                .buttonStyle(.bordered)
                                .controlSize(.small)

                                Toggle("Approve audio for export", isOn: $draftAudioApproved)
                                    .toggleStyle(.checkbox)
                                    .font(.system(size: 12))
                                    .onChange(of: draftAudioApproved) { _, approved in
                                        core.saveFeedback(
                                            for: entry,
                                            rating: draftRating ?? diag.review?.rating,
                                            intendedOutput: draftIntent,
                                            category: draftCategory,
                                            audioApprovedForExport: approved,
                                            notes: diag.review?.notes
                                        )
                                    }

                                Spacer()

                                Button("Delete audio") {
                                    stopAudioPlayback()
                                    draftAudioApproved = false
                                    core.deleteAudio(for: entry)
                                }
                                .buttonStyle(.bordered)
                                .tint(.red)
                                .controlSize(.small)
                            }
                            .padding(10)
                            .background(
                                RoundedRectangle(cornerRadius: 7, style: .continuous)
                                    .fill(Palette.cardBg)
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 7, style: .continuous)
                                            .strokeBorder(Palette.border, lineWidth: 1)
                                    )
                            )
                        } else if core.canAttachPendingAudio(for: entry) {
                            HStack(spacing: 8) {
                                Text("Latest recording audio still in memory.")
                                    .font(.system(size: 12))
                                    .foregroundStyle(Palette.textMuted)
                                Spacer()
                                Button("Save local WAV") {
                                    core.attachPendingAudio(for: entry)
                                }
                                .buttonStyle(.bordered)
                                .controlSize(.small)
                            }
                        }
                    }
#endif

                    VStack(alignment: .leading, spacing: 8) {
                        HistoryFactRow(label: "Language", value: languageName(for: entry.language))
                        if entry.durationSeconds > 0 {
                            HistoryFactRow(label: "Duration", value: String(format: "%.1f s", entry.durationSeconds))
                        }
                        HistoryFactRow(label: "Delivery", value: entry.deliveryLabel)
                        HistoryFactRow(label: "Saved", value: entry.date.formatted(date: .abbreviated, time: .shortened))
                    }
                    .padding(.top, 2)

                    HStack(spacing: 8) {
                        Button(copiedDetail ? "Copied" : "Copy") {
                            let pb = NSPasteboard.general
                            pb.clearContents()
                            pb.setString(entry.text, forType: .string)
                            copiedDetail = true
                            DispatchQueue.main.asyncAfter(deadline: .now() + 1.2) { copiedDetail = false }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.small)

                        if deleteArmedID == entry.id {
                            Button("Confirm delete") {
#if DEDUB_EXPERIMENTAL
                                stopAudioPlayback()
#endif
                                withAnimation(.spring(duration: 0.22, bounce: 0.0)) {
                                    core.deleteDictationEntry(entry)
                                    deleteArmedID = nil
                                }
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(.red)
                            .controlSize(.small)

                            Button("Cancel") {
                                withAnimation(.spring(duration: 0.22, bounce: 0.0)) {
                                    deleteArmedID = nil
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                        } else {
                            Button("Delete…") {
                                withAnimation(.spring(duration: 0.22, bounce: 0.0)) {
                                    deleteArmedID = entry.id
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                        }
                    }
                }
                .id(entry.id)
                .transition(.opacity)
                .padding(.horizontal, 24)
                .padding(.vertical, 20)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(NoScrollBars())
            }
            .scrollIndicators(.hidden)
        }
    }

    private func languageName(for code: String) -> String {
        core.availablePacks.first(where: { $0.language == code })?.displayName ?? code.uppercased()
    }
}

#if DEDUB_EXPERIMENTAL
private struct HistoryComparisonBlock: View {
    let label: String
    let text: String

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(label)
                .font(.system(size: 11, weight: .semibold))
                .foregroundStyle(Palette.textMuted)
            Text(text)
                .font(.system(size: 12))
                .foregroundStyle(Palette.textPrimary)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

@MainActor
private func exportReviewedWithConsent(core: CoreBridge) {
    let summary = core.previewTrainingExportSummary()
    let alert = NSAlert()
    alert.messageText = "Export Reviewed Training Pairs"
    if summary.exportedCount == 0 {
        alert.informativeText = "No reviewed pairs are ready to export yet.\n\nCollected diagnostics: \(summary.totalDiagnostics)\nSkipped unreviewed: \(summary.skippedUnreviewedCount)\nBad entries missing your corrected text: \(summary.skippedBadWithoutCorrectionCount)\n\nMark entries as Good or mark Bad and save your Intended output in History first."
        alert.addButton(withTitle: "OK")
        alert.runModal()
        return
    }
    alert.informativeText = """
    This creates a local JSONL dataset containing ONLY your explicitly reviewed examples (unreviewed diagnostics and uncorrected Bad outputs are excluded). Nothing is uploaded.

    - Ready to export: \(summary.exportedCount) pairs (\(summary.trainCount) train, \(summary.evalCount) eval)
    - Good kept: \(summary.goodCount) | Bad with correction: \(summary.badCorrectedCount)
    - Excluded unreviewed: \(summary.skippedUnreviewedCount) | Excluded uncorrected Bad: \(summary.skippedBadWithoutCorrectionCount)
    - Explicitly approved audio clips: \(summary.audioExportedCount)
    """
    alert.addButton(withTitle: "Choose Save Location…")
    alert.addButton(withTitle: "Cancel")
    guard alert.runModal() == .alertFirstButtonReturn else { return }

    let panel = NSSavePanel()
    panel.canCreateDirectories = true
    let day = String(ISO8601DateFormatter().string(from: Date()).prefix(10))
    panel.nameFieldStringValue = "dedub-v5-reviewed-\(day).jsonl"
    if let jsonlType = UTType(filenameExtension: "jsonl") {
        panel.allowedContentTypes = [jsonlType, .plainText]
    }
    guard panel.runModal() == .OK, let dst = panel.url else { return }

    do {
        let written = try core.exportReviewedTrainingPairs(to: dst, copyApprovedAudio: true)
        let done = NSAlert()
        done.messageText = "Export Complete"
        done.informativeText = "Saved \(written.exportedCount) reviewed pairs (\(written.trainCount) train, \(written.evalCount) eval, \(written.audioExportedCount) audio clips) to:\n\(dst.path)"
        done.addButton(withTitle: "Reveal in Finder")
        done.addButton(withTitle: "Done")
        if done.runModal() == .alertFirstButtonReturn {
            NSWorkspace.shared.activateFileViewerSelecting([dst])
        }
    } catch {
        let errAlert = NSAlert()
        errAlert.messageText = "Export Failed"
        errAlert.informativeText = error.localizedDescription
        errAlert.runModal()
    }
}
#endif

private struct HistoryListRow: View {
    let entry: DictationEntry
#if DEDUB_EXPERIMENTAL
    let diagnostic: CleanupDiagnosticLog.Entry?
#endif
    let selected: Bool
    let namespace: Namespace.ID
    let onSelect: () -> Void
    @State private var hovered = false
    @State private var copied = false

    var body: some View {
        Button(action: onSelect) {
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 8) {
                    Text(entry.text.replacingOccurrences(of: "\n", with: " "))
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(Palette.textPrimary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                    Spacer(minLength: 4)
                    ZStack(alignment: .trailing) {
                        HStack(spacing: 4) {
#if DEDUB_EXPERIMENTAL
                            if diagnostic?.audioRelativePath != nil {
                                Image(systemName: "waveform")
                                    .font(.system(size: 10))
                                    .foregroundStyle(Palette.textMuted)
                            }
                            if let rating = diagnostic?.review?.rating {
                                Image(systemName: rating == .good ? "hand.thumbsup.fill" : "hand.thumbsdown.fill")
                                    .font(.system(size: 10))
                                    .foregroundStyle(rating == .good ? Color.green : Color.orange)
                            }
#endif
                            Text(relativeAge(from: entry.date))
                                .font(.system(size: 11).monospacedDigit())
                                .foregroundStyle(Palette.textMuted)
                        }
                        .opacity(hovered ? 0 : 1)
                        Button {
                            let pb = NSPasteboard.general
                            pb.clearContents()
                            pb.setString(entry.text, forType: .string)
                            copied = true
                            DispatchQueue.main.asyncAfter(deadline: .now() + 1.0) { copied = false }
                        } label: {
                            Image(systemName: copied ? "checkmark" : "doc.on.doc")
                                .font(.system(size: 11))
                                .foregroundStyle(copied ? Palette.accentBlue : Palette.textMuted)
                                .frame(width: 22, height: 20)
                        }
                        .buttonStyle(.plain)
                        .opacity(hovered ? 1 : 0)
                    }
                    .animation(.easeOut(duration: 0.14), value: hovered)
                }
                Text("Dictation · \(entry.language.uppercased())")
                    .font(.system(size: 11.5))
                    .foregroundStyle(Palette.textMuted)
                    .lineLimit(1)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 8)
            .frame(minHeight: 52, alignment: .leading)
            .background {
                if selected {
                    RoundedRectangle(cornerRadius: 7, style: .continuous)
                        .fill(Palette.selectionBg)
                        .matchedGeometryEffect(id: "historySelected", in: namespace)
                } else if hovered {
                    RoundedRectangle(cornerRadius: 7, style: .continuous)
                        .fill(Palette.hoverBg)
                }
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovered = $0 }
    }

    private func relativeAge(from date: Date) -> String {
        let secs = max(0, Int(Date().timeIntervalSince(date)))
        if secs < 60 { return "now" }
        let mins = secs / 60
        if mins < 60 { return "\(mins)m" }
        let hours = mins / 60
        if hours < 24 { return "\(hours)h" }
        return "\(hours / 24)d"
    }
}

private struct HistoryFactRow: View {
    let label: String
    let value: String

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(label)
                .font(.system(size: 12))
                .foregroundStyle(Palette.textMuted)
                .frame(width: 84, alignment: .leading)
            Text(value)
                .font(.system(size: 12.5))
                .foregroundStyle(Palette.textPrimary)
        }
    }
}

// MARK: - Languages

private struct LanguagesPane: View {
    @EnvironmentObject var core: CoreBridge
    @State private var showDetails = false

    var body: some View {
        VStack(alignment: .leading, spacing: 20) {
            if !core.evalOutput.isEmpty {
                SectionBlock(title: "Accuracy check") {
                    SettingsCard {
                        VStack(alignment: .leading, spacing: 8) {
                            Text(core.evalSummary)
                                .font(.system(size: 13, weight: .medium))
                                .foregroundStyle(Palette.textPrimary)
                            Button(showDetails ? "Hide details" : "Show details") {
                                withAnimation(.spring(duration: 0.24, bounce: 0.0)) {
                                    showDetails.toggle()
                                }
                            }
                            .buttonStyle(.plain)
                            .font(.system(size: 12))
                            .foregroundStyle(Palette.accentBlue)

                            FoldingSlot(isOpen: showDetails) {
                                ScrollView(.horizontal, showsIndicators: false) {
                                    Text(core.evalOutput)
                                        .font(.system(size: 11.5, design: .monospaced))
                                        .foregroundStyle(Palette.textMuted)
                                        .textSelection(.enabled)
                                        .background(NoScrollBars())
                                }
                                .scrollIndicators(.hidden)
                            }
                        }
                        .padding(14)
                    }
                }
            }

            SectionBlock(title: "Auto language detection") {
                SettingsCard {
                    VStack(alignment: .leading, spacing: 14) {
                        HStack(spacing: 12) {
                            Image(systemName: "sparkles")
                                .font(.system(size: 14.5))
                                .foregroundStyle(core.selectedLanguage == "auto" ? Palette.accentBlue : Palette.textMuted)
                                .frame(width: 18)
                            VStack(alignment: .leading, spacing: 3) {
                                Text("Auto (Detect from My languages)")
                                    .font(.system(size: 13.5, weight: .medium))
                                    .foregroundStyle(Palette.textPrimary)
                                Text(core.selectedLanguage == "auto"
                                     ? (core.lastDetectedLanguage.isEmpty
                                        ? "Listening for \(core.allowedLanguagesSummary)"
                                        : "Last heard: \(SpokenLanguageCatalog.name(for: core.lastDetectedLanguage))")
                                     : "Automatically switches between the 2 or 3 languages you speak")
                                    .font(.system(size: 12))
                                    .foregroundStyle(Palette.textMuted)
                            }
                            Spacer(minLength: 12)
                            if core.selectedLanguage == "auto" {
                                HStack(spacing: 5) {
                                    Circle()
                                        .fill(Color.green.opacity(0.85))
                                        .frame(width: 6, height: 6)
                                    Text("Active")
                                        .font(.system(size: 11.5, weight: .medium))
                                        .foregroundStyle(Palette.textPrimary)
                                }
                                .padding(.horizontal, 10)
                                .padding(.vertical, 4)
                                .background(
                                    Capsule()
                                        .fill(.ultraThinMaterial)
                                        .overlay(Capsule().fill(Color.white.opacity(0.06)))
                                        .overlay(Capsule().strokeBorder(Palette.borderStrong, lineWidth: 0.5))
                                )
                            } else {
                                GlassActionButton("Use") {
                                    core.selectLanguage("auto")
                                }
                            }
                        }

                        CardDivider()

                        VStack(alignment: .leading, spacing: 8) {
                            Text("My languages")
                                .font(.system(size: 12.5, weight: .medium))
                                .foregroundStyle(Palette.textPrimary)
                            Text("Pick the languages you actually speak so Auto never guesses an unrelated language on short phrases.")
                                .font(.system(size: 11.5))
                                .foregroundStyle(Palette.textMuted)
                            LazyVGrid(columns: [GridItem(.adaptive(minimum: 112), spacing: 8)], spacing: 8) {
                                ForEach(SpokenLanguageCatalog.all) { lang in
                                    let on = core.allowedLanguages.contains(lang.code)
                                    Button {
                                        core.toggleAllowedLanguage(lang.code)
                                    } label: {
                                        HStack(spacing: 6) {
                                            Image(systemName: on ? "checkmark.circle.fill" : "circle")
                                                .font(.system(size: 11))
                                                .foregroundStyle(on ? Palette.accentBlue : Palette.textMuted.opacity(0.6))
                                            Text(lang.name)
                                                .font(.system(size: 12, weight: on ? .medium : .regular))
                                                .foregroundStyle(on ? Palette.textPrimary : Palette.textMuted)
                                                .lineLimit(1)
                                            Spacer(minLength: 0)
                                        }
                                        .padding(.horizontal, 10)
                                        .padding(.vertical, 6)
                                        .background(
                                            RoundedRectangle(cornerRadius: 7, style: .continuous)
                                                .fill(on ? Color.white.opacity(0.09) : Color.white.opacity(0.03))
                                                .overlay(
                                                    RoundedRectangle(cornerRadius: 7, style: .continuous)
                                                        .strokeBorder(on ? Palette.borderStrong : Palette.border, lineWidth: 0.75)
                                                )
                                        )
                                    }
                                    .buttonStyle(.plain)
                                }
                            }
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 13)
                }
            }

            SectionBlock(title: "Available languages") {
                SettingsCard {
                    ForEach(Array(core.availablePacks.enumerated()), id: \.element.id) { idx, pack in
                        if idx > 0 { CardDivider() }
                        let active = core.selectedLanguage == pack.language
                        HStack(spacing: 12) {
                            Image(systemName: "globe")
                                .font(.system(size: 14.5))
                                .foregroundStyle(active ? Palette.accentBlue : Palette.textMuted)
                                .frame(width: 18)
                            VStack(alignment: .leading, spacing: 3) {
                                HStack(spacing: 8) {
                                    Text(pack.displayName)
                                        .font(.system(size: 13.5, weight: .medium))
                                        .foregroundStyle(Palette.textPrimary)
                                    Text(pack.accuracyGoalLabel)
                                        .font(.system(size: 10.5, weight: .medium))
                                        .foregroundStyle(Palette.textMuted)
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 2)
                                        .background(Capsule().fill(Color.white.opacity(0.06)))
                                }
                                Text(pack.friendlySummary)
                                    .font(.system(size: 12))
                                    .foregroundStyle(Palette.textMuted)
                            }
                            Spacer(minLength: 12)
                            if active {
                                HStack(spacing: 5) {
                                    Circle()
                                        .fill(Color.green.opacity(0.85))
                                        .frame(width: 6, height: 6)
                                    Text("Active")
                                        .font(.system(size: 11.5, weight: .medium))
                                        .foregroundStyle(Palette.textPrimary)
                                }
                                .padding(.horizontal, 10)
                                .padding(.vertical, 4)
                                .background(
                                    Capsule()
                                        .fill(.ultraThinMaterial)
                                        .overlay(Capsule().fill(Color.white.opacity(0.06)))
                                        .overlay(Capsule().strokeBorder(Palette.borderStrong, lineWidth: 0.5))
                                )
                            } else {
                                GlassActionButton("Use") {
                                    core.selectLanguage(pack.language)
                                }
                            }
                        }
                        .padding(.horizontal, 16)
                        .padding(.vertical, 12)
                    }
                }
            }
        }
    }
}

// MARK: - Labs

private struct LabsPane: View {
    @EnvironmentObject var core: CoreBridge
    let tab: LabsTab

    private var anyLabOn: Bool {
        let shared = core.cursorHaloEnabled || core.quietMicBoostEnabled || core.screenVocabularyEnabled ||
            core.smartCleanupEnabled || core.appleCleanupEnabled || core.learnCorrectionsEnabled
#if DEDUB_EXPERIMENTAL
        return shared || core.quickFeedbackEnabled || core.cleanupDiagnosticsEnabled
#else
        return shared
#endif
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 20) {
            if tab == .enabled && !anyLabOn {
                VStack(spacing: 8) {
                    Spacer().frame(height: 40)
                    Image(systemName: "flask")
                        .font(.system(size: 26, weight: .light))
                        .foregroundStyle(Palette.textMuted.opacity(0.7))
                    Text("No labs enabled")
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(Palette.textPrimary)
                    Text("Turn on experimental features in Discover to try them out.")
                        .font(.system(size: 12.5))
                        .foregroundStyle(Palette.textMuted)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 28)
            } else {
                SectionBlock(title: tab == .discover ? "New in Labs" : "Enabled labs") {
                    SettingsCard {
                        if tab == .discover || core.cursorHaloEnabled {
                            SettingsRow(
                                icon: "sparkles",
                                title: "120fps pointer halo",
                                description: "Draws glowing rotating hexagons near your cursor while listening"
                            ) {
                                CapsuleSwitch(isOn: $core.cursorHaloEnabled)
                            }
                        }
                        if (tab == .discover) || (core.cursorHaloEnabled && core.quietMicBoostEnabled) {
                            CardDivider()
                        }
                        if tab == .discover || core.quietMicBoostEnabled {
                            SettingsRow(
                                icon: "waveform.and.magnifyingglass",
                                title: "Quiet voice boost",
                                description: "Automatically boosts soft audio when speaking across the room"
                            ) {
                                CapsuleSwitch(isOn: $core.quietMicBoostEnabled)
                            }
                        }
                        if (tab == .discover) ||
                            ((core.cursorHaloEnabled || core.quietMicBoostEnabled) && core.screenVocabularyEnabled) {
                            CardDivider()
                        }
                        if tab == .discover || core.screenVocabularyEnabled {
                            VStack(spacing: 0) {
                                SettingsRow(
                                    icon: "text.viewfinder",
                                    title: "Words on screen",
                                    description: "Temporarily boosts names, files, and technical terms visible in your focused window"
                                ) {
                                    CapsuleSwitch(isOn: $core.screenVocabularyEnabled)
                                }
                                if !core.permissions.axTrusted {
                                    PermissionInlineCallout(
                                        message: "Accessibility access is needed to read visible window terms.",
                                        buttonTitle: "Allow"
                                    ) {
                                        core.permissions.request(.accessibility)
                                    }
                                }
                            }
                        }
                        if tab == .discover || ((core.cursorHaloEnabled || core.quietMicBoostEnabled || core.screenVocabularyEnabled) && core.learnCorrectionsEnabled) {
                            CardDivider()
                        }
                        if tab == .discover || core.learnCorrectionsEnabled {
                            SettingsRow(
                                icon: "wand.and.stars.inverse",
                                title: "Learn from corrections",
                                description: "Watches edits you make right after pasting and saves corrected names and terms to Vocabulary"
                            ) {
                                CapsuleSwitch(isOn: $core.learnCorrectionsEnabled)
                            }
                        }
                        if tab == .discover || ((core.cursorHaloEnabled || core.quietMicBoostEnabled || core.screenVocabularyEnabled || core.learnCorrectionsEnabled) && core.smartCleanupEnabled) {
                            CardDivider()
                        }
                        if tab == .discover || core.smartCleanupEnabled {
                            SettingsRow(
                                icon: "sparkles.rectangle.stack",
                                title: "Experimental Smart Cleanup (Offline 2B)",
                                description: core.smartCleanupDescription
                            ) {
                                CapsuleSwitch(isOn: $core.smartCleanupEnabled)
                                    .disabled(!core.smartCleanupAvailable && !core.smartCleanupEnabled)
                            }
                        }
                        if tab == .discover || ((core.cursorHaloEnabled || core.quietMicBoostEnabled || core.screenVocabularyEnabled || core.learnCorrectionsEnabled || core.smartCleanupEnabled) && core.appleCleanupEnabled) {
                            CardDivider()
                        }
                        if tab == .discover || core.appleCleanupEnabled {
                            SettingsRow(
                                icon: "apple.intelligence",
                                title: "Clean up with Apple Intelligence",
                                description: core.smartCleanupEnabled
                                    ? "Disabled while Experimental Smart Cleanup is active (cannot run simultaneously)"
                                    : core.appleCleanupDescription
                            ) {
                                CapsuleSwitch(isOn: $core.appleCleanupEnabled)
                                    .disabled(!core.appleCleanupAvailable && !core.appleCleanupEnabled)
                            }
                        }
#if DEDUB_EXPERIMENTAL
                        if tab == .discover || ((core.cursorHaloEnabled || core.quietMicBoostEnabled || core.screenVocabularyEnabled || core.learnCorrectionsEnabled || core.smartCleanupEnabled || core.appleCleanupEnabled) && core.quickFeedbackEnabled) {
                            CardDivider()
                        }
                        if tab == .discover || core.quickFeedbackEnabled {
                            SettingsRow(
                                icon: "hand.thumbsup.fill",
                                title: "Post-dictation quick feedback",
                                description: "Shows minimal Good/Bad buttons for 5s after dictation without stealing focus (works even if the recording pill is off)"
                            ) {
                                CapsuleSwitch(isOn: $core.quickFeedbackEnabled)
                            }
                        }
                        if tab == .discover || ((core.cursorHaloEnabled || core.quietMicBoostEnabled || core.screenVocabularyEnabled || core.learnCorrectionsEnabled || core.smartCleanupEnabled || core.appleCleanupEnabled || core.quickFeedbackEnabled) && core.cleanupDiagnosticsEnabled) {
                            CardDivider()
                        }
                        if tab == .discover || core.cleanupDiagnosticsEnabled {
                            VStack(spacing: 0) {
                                SettingsRow(
                                    icon: "doc.text.magnifyingglass",
                                    title: "Local cleanup comparison log",
                                    description: "Opt-in local-only JSONL recording raw speech, cleanup variants, latency, and History feedback (never uploaded)"
                                ) {
                                    CapsuleSwitch(isOn: $core.cleanupDiagnosticsEnabled)
                                }
                                if core.cleanupDiagnosticsEnabled {
                                    CardDivider()
                                    SettingsRow(
                                        icon: "waveform.circle",
                                        title: "Optional local audio retention",
                                        description: core.audioRetentionPolicy.description
                                    ) {
                                        Picker("Audio retention", selection: $core.audioRetentionPolicy) {
                                            ForEach(AudioRetentionPolicy.allCases) { p in
                                                Text(p.title).tag(p)
                                            }
                                        }
                                        .labelsHidden()
                                        .pickerStyle(.menu)
                                        .controlSize(.small)
                                    }
                                    if core.audioStats.fileCount > 0 {
                                        HStack(spacing: 8) {
                                            let mb = Double(core.audioStats.totalBytes) / (1024 * 1024)
                                            Text(String(format: "Retained audio: %d file(s), %.2f MB", core.audioStats.fileCount, mb))
                                                .font(.system(size: 11))
                                                .foregroundStyle(Palette.textMuted)
                                            Spacer()
                                            GlassActionButton("Clear audio") {
                                                core.clearAllRetainedAudio()
                                            }
                                        }
                                        .padding(.horizontal, 16)
                                        .padding(.bottom, 8)
                                    }
                                    HStack(spacing: 8) {
                                        Text(CleanupDiagnosticLog.resolvedLogURL().path)
                                            .font(.system(size: 11, design: .monospaced))
                                            .foregroundStyle(Palette.textMuted)
                                            .lineLimit(1)
                                            .truncationMode(.middle)
                                        Spacer()
                                        GlassActionButton("Reveal") {
                                            let url = CleanupDiagnosticLog.resolvedLogURL()
                                            if FileManager.default.fileExists(atPath: url.path) {
                                                NSWorkspace.shared.activateFileViewerSelecting([url])
                                            } else {
                                                NSWorkspace.shared.open(url.deletingLastPathComponent())
                                            }
                                        }
                                        GlassActionButton("Export…") {
                                            exportReviewedWithConsent(core: core)
                                        }
                                        GlassActionButton("Clear") {
                                            core.clearAllDiagnostics()
                                        }
                                    }
                                    .padding(.horizontal, 16)
                                    .padding(.bottom, 12)
                                }
                            }
                        }
#endif
                    }
                }
            }

            if tab == .discover {
                SectionBlock(title: "Status") {
                    SettingsCard {
                        SettingsRow(
                            icon: "cpu",
                            title: "Speech engine",
                            description: core.isCoreConnected
                                ? "Ready offline (\(core.displayVersion))"
                                : "Loading speech models…"
                        ) {
                            EmptyView()
                        }
                        CardDivider()
                        SettingsRow(
                            icon: "brain",
                            title: "Active model",
                            description: core.hardwareSummary.isEmpty
                                ? core.activeModelName
                                : "\(core.activeModelName) (\(core.hardwareSummary))"
                        ) {
                            EmptyView()
                        }
                        CardDivider()
                        SettingsRow(
                            icon: "mic",
                            title: "Selected microphone",
                            description: core.activeMicName
                        ) {
                            EmptyView()
                        }
                    }
                }
            }
        }
    }
}

// MARK: - Shared Controls

private struct CapsuleSwitch: View {
    @Binding var isOn: Bool

    var body: some View {
        Button {
            withAnimation(.spring(duration: 0.22, bounce: 0.14)) {
                isOn.toggle()
            }
        } label: {
            ZStack(alignment: isOn ? .trailing : .leading) {
                Capsule()
                    .fill(isOn ? Palette.accentBlue : Color.white.opacity(0.14))
                    .overlay(
                        Capsule()
                            .strokeBorder(isOn ? Color.clear : Color.white.opacity(0.12), lineWidth: 1)
                    )
                    .frame(width: 34, height: 19)
                Circle()
                    .fill(Color.white)
                    .shadow(color: .black.opacity(0.25), radius: 1.5, y: 0.5)
                    .frame(width: 15, height: 15)
                    .padding(2)
            }
            .contentShape(Rectangle().inset(by: -6))
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(.isToggle)
        .accessibilityValue(isOn ? "On" : "Off")
    }
}

private struct OutsideClickWatcher: NSViewRepresentable {
    let enabled: Bool
    let insideRects: () -> [CGRect]
    let onOutsideClick: () -> Void

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> NSView {
        let v = NSView()
        context.coordinator.hostView = v
        return v
    }

    func updateNSView(_ nsView: NSView, context: Context) {
        context.coordinator.hostView = nsView
        context.coordinator.insideRects = insideRects
        context.coordinator.onOutsideClick = onOutsideClick
        context.coordinator.setEnabled(enabled)
    }

    static func dismantleNSView(_ nsView: NSView, coordinator: Coordinator) {
        coordinator.setEnabled(false)
    }

    @MainActor
    final class Coordinator {
        weak var hostView: NSView?
        var insideRects: () -> [CGRect] = { [] }
        var onOutsideClick: () -> Void = {}
        private var monitor: Any?

        func setEnabled(_ enabled: Bool) {
            if enabled && monitor == nil {
                monitor = NSEvent.addLocalMonitorForEvents(matching: .leftMouseDown) { [weak self] event in
                    self?.handle(event)
                    return event
                }
            } else if !enabled, let monitor {
                NSEvent.removeMonitor(monitor)
                self.monitor = nil
            }
        }

        private func handle(_ event: NSEvent) {
            guard let view = hostView, let window = view.window, event.window === window else { return }
            let local = view.convert(event.locationInWindow, from: nil)
            // NSView uses bottom-left origin when not flipped; convert to top-left SwiftUI coords.
            let yTop = view.isFlipped ? local.y : (view.bounds.height - local.y)
            let pt = CGPoint(x: local.x, y: yTop)
            if !insideRects().contains(where: { $0.contains(pt) }) {
                onOutsideClick()
            }
        }
    }
}

private final class ZeroScroller: NSScroller {
    override class var isCompatibleWithOverlayScrollers: Bool { true }
    override class func scrollerWidth(for controlSize: NSControl.ControlSize, scrollerStyle: NSScroller.Style) -> CGFloat { 0 }
    override var isHidden: Bool {
        get { true }
        set {}
    }
    override func draw(_ dirtyRect: NSRect) {}
    override func drawKnob() {}
    override func drawKnobSlot(in slotRect: NSRect, highlight flag: Bool) {}
}

/// Permanently disables AppKit scrollbars across the enclosing window (even when
/// macOS System Settings -> Appearance -> Show scroll bars is set to "Always")
/// while keeping trackpad/wheel scrolling working.
private struct NoScrollBars: NSViewRepresentable {
    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> ProbeView {
        let v = ProbeView()
        v.onAttachOrLayout = { [weak coord = context.coordinator, weak v] in
            guard let v else { return }
            coord?.attachAndStrip(from: v)
        }
        DispatchQueue.main.async { [weak coord = context.coordinator, weak v] in
            guard let v else { return }
            coord?.attachAndStrip(from: v)
        }
        return v
    }

    func updateNSView(_ nsView: ProbeView, context: Context) {
        context.coordinator.attachAndStrip(from: nsView)
        DispatchQueue.main.async { [weak coord = context.coordinator, weak nsView] in
            guard let nsView else { return }
            coord?.attachAndStrip(from: nsView)
        }
    }

    static func silence(_ sv: NSScrollView) {
        sv.scrollerStyle = .overlay
        sv.autohidesScrollers = true
        if sv.hasVerticalScroller { sv.hasVerticalScroller = false }
        if sv.hasHorizontalScroller { sv.hasHorizontalScroller = false }
        if !(sv.verticalScroller is ZeroScroller) {
            sv.verticalScroller = ZeroScroller()
        }
        if !(sv.horizontalScroller is ZeroScroller) {
            sv.horizontalScroller = ZeroScroller()
        }
        sv.verticalScroller?.isHidden = true
        sv.horizontalScroller?.isHidden = true
        sv.verticalScroller?.alphaValue = 0
        sv.horizontalScroller?.alphaValue = 0
    }

    final class ProbeView: NSView {
        var onAttachOrLayout: (() -> Void)?
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            onAttachOrLayout?()
        }
        override func layout() {
            super.layout()
            onAttachOrLayout?()
        }
    }

    final class Coordinator: NSObject {
        private var observed: [ObjectIdentifier: [NSKeyValueObservation]] = [:]
        private var windowObserver: NSObjectProtocol?
        private weak var attachedWindow: NSWindow?
        private var guarding = false

        deinit {
            if let windowObserver {
                NotificationCenter.default.removeObserver(windowObserver)
            }
            observed.removeAll()
        }

        func attachAndStrip(from view: NSView) {
            var cur: NSView? = view
            while let parent = cur {
                if let sv = parent as? NSScrollView {
                    watch(sv)
                }
                cur = parent.superview
            }
            if let win = view.window {
                if attachedWindow !== win {
                    attachedWindow = win
                    if let windowObserver {
                        NotificationCenter.default.removeObserver(windowObserver)
                    }
                    windowObserver = NotificationCenter.default.addObserver(
                        forName: NSWindow.didUpdateNotification,
                        object: win,
                        queue: .main
                    ) { [weak self, weak win] _ in
                        guard let root = win?.contentView else { return }
                        self?.walkAndSilence(root)
                    }
                }
                if let root = win.contentView {
                    walkAndSilence(root)
                }
            }
        }

        private func walkAndSilence(_ view: NSView) {
            if let sv = view as? NSScrollView {
                watch(sv)
            }
            for sub in view.subviews {
                walkAndSilence(sub)
            }
        }

        private func watch(_ sv: NSScrollView) {
            if !guarding {
                guarding = true
                NoScrollBars.silence(sv)
                guarding = false
            }
            let id = ObjectIdentifier(sv)
            guard observed[id] == nil else { return }
            let enforce: (NSScrollView) -> Void = { [weak self] scroll in
                guard let self, !self.guarding else { return }
                self.guarding = true
                NoScrollBars.silence(scroll)
                self.guarding = false
            }
            observed[id] = [
                sv.observe(\.hasVerticalScroller, options: [.new]) { scroll, _ in enforce(scroll) },
                sv.observe(\.hasHorizontalScroller, options: [.new]) { scroll, _ in enforce(scroll) },
                sv.observe(\.scrollerStyle, options: [.new]) { scroll, _ in enforce(scroll) },
                sv.observe(\.verticalScroller, options: [.new]) { scroll, _ in enforce(scroll) },
                sv.observe(\.horizontalScroller, options: [.new]) { scroll, _ in enforce(scroll) },
            ]
        }
    }
}

private struct WindowDragArea: NSViewRepresentable {
    func makeNSView(context: Context) -> DragNSView { DragNSView() }
    func updateNSView(_ nsView: DragNSView, context: Context) {}

    final class DragNSView: NSView {
        override func mouseDown(with event: NSEvent) {
            window?.performDrag(with: event)
        }
    }
}

private struct SectionBlock<Content: View>: View {
    let title: String
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title)
                .font(.system(size: 13, weight: .medium))
                .foregroundStyle(Palette.textPrimary)
            content
        }
    }
}

private struct SettingsCard<Content: View>: View {
    @ViewBuilder let content: Content

    var body: some View {
        VStack(spacing: 0) {
            content
        }
        .background(
            RoundedRectangle(cornerRadius: 8, style: .continuous)
                .fill(Palette.cardBg)
                .overlay(
                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                        .strokeBorder(Palette.border, lineWidth: 1)
                )
        )
    }
}

private struct CardDivider: View {
    var body: some View {
        Rectangle()
            .fill(Palette.divider)
            .frame(height: 1)
    }
}

private struct SettingsRow<Accessory: View>: View {
    let icon: String
    let title: String
    let description: String?
    let tag: String?
    @ViewBuilder let accessory: Accessory

    init(
        icon: String,
        title: String,
        description: String? = nil,
        tag: String? = nil,
        @ViewBuilder accessory: () -> Accessory
    ) {
        self.icon = icon
        self.title = title
        self.description = description
        self.tag = tag
        self.accessory = accessory()
    }

    var body: some View {
        HStack(alignment: description == nil ? .center : .top, spacing: 12) {
            Image(systemName: icon)
                .font(.system(size: 14, weight: .regular))
                .foregroundStyle(Palette.textMuted)
                .frame(width: 18)
                .padding(.top, description == nil ? 0 : 2)

            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(title)
                        .font(.system(size: 13.5, weight: .regular))
                        .foregroundStyle(Palette.textPrimary)
                    if let tag {
                        Text(tag)
                            .font(.system(size: 10, weight: .medium))
                            .foregroundStyle(Palette.textMuted)
                            .padding(.horizontal, 6)
                            .padding(.vertical, 1.5)
                            .background(
                                RoundedRectangle(cornerRadius: 5, style: .continuous)
                                    .fill(Color.white.opacity(0.06))
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 5, style: .continuous)
                                            .strokeBorder(Palette.border, lineWidth: 0.5)
                                    )
                            )
                    }
                }
                if let description, !description.isEmpty {
                    Text(description)
                        .font(.system(size: 12))
                        .foregroundStyle(Palette.textMuted)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            Spacer(minLength: 16)
            accessory
        }
        .padding(.horizontal, 16)
        .padding(.vertical, description == nil ? 12 : 13)
        .frame(minHeight: description == nil ? 44 : 56)
    }
}

private struct KeycapBadge: View {
    let label: String

    var body: some View {
        Text(label)
            .font(.system(size: 12, weight: .medium))
            .foregroundStyle(Palette.textPrimary)
            .frame(minWidth: 24, minHeight: 24)
            .padding(.horizontal, 6)
            .background(
                RoundedRectangle(cornerRadius: 6, style: .continuous)
                    .fill(Palette.keycapBg)
                    .overlay(
                        RoundedRectangle(cornerRadius: 6, style: .continuous)
                            .strokeBorder(Palette.border, lineWidth: 1)
                    )
            )
    }
}

private struct ValueDisclosureButton: View {
    let text: String
    let hiddenWhileOpen: Bool
    let action: () -> Void
    @State private var hovered = false

    var body: some View {
        Button(action: action) {
            HStack(spacing: 5) {
                Text(text)
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(hovered ? .white : Palette.textPrimary)
                Image(systemName: "chevron.right")
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundStyle(Palette.textMuted)
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 4)
            .background(
                RoundedRectangle(cornerRadius: 6, style: .continuous)
                    .fill(hovered ? Palette.hoverBg : .clear)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .opacity(hiddenWhileOpen ? 0 : 1)
        .onHover { hovered = $0 }
    }
}

private struct FoldHeightKey: PreferenceKey {
    static var defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) {
        value = max(value, nextValue())
    }
}

private struct FoldingSlot<Content: View>: View {
    let isOpen: Bool
    @ViewBuilder let content: Content
    @State private var contentHeight: CGFloat = 0

    var body: some View {
        content
            .fixedSize(horizontal: false, vertical: true)
            .background(
                GeometryReader { proxy in
                    Color.clear.preference(key: FoldHeightKey.self, value: proxy.size.height)
                }
            )
            .onPreferenceChange(FoldHeightKey.self) { h in
                if h > 0 { contentHeight = h }
            }
            .frame(height: isOpen ? max(contentHeight, 1) : 0, alignment: .top)
            .clipped()
            .opacity(isOpen ? 1 : 0)
            .allowsHitTesting(isOpen)
            .animation(.spring(duration: 0.26, bounce: 0.0), value: isOpen)
    }
}

private struct PermissionSettingRow: View {
    let kind: PermissionKind
    let state: PermissionControlState
    var isAdHocBundle: Bool = false
    let action: () -> Void

    private var iconName: String {
        switch kind {
        case .microphone: return "mic.slash"
        case .accessibility: return "hand.raised"
        }
    }

    private var title: String {
        switch kind {
        case .microphone: return "Microphone"
        case .accessibility: return "Accessibility"
        }
    }

    private var subtitle: String {
        if state == .needsRestart {
            return "Turns on when Dedub restarts"
        }
        if state == .stale {
            return kind == .accessibility
                ? "Toggle off and back on, or click Refresh if an older Dedub build is stuck in System Settings"
                : "Microphone access is still off in System Settings"
        }
        switch kind {
        case .microphone:
            return "Dedub cannot hear your voice until microphone access is restored"
        case .accessibility:
            return isAdHocBundle
                ? "Lets Dedub auto-paste and read Words on screen. After rebuilding this app, click Allow to refresh System Settings"
                : "Lets Dedub auto-paste dictations and read Words on screen"
        }
    }

    private var buttonLabel: String {
        switch state {
        case .needsRestart: return "Restart Dedub"
        case .stale: return "Refresh"
        case .ready, .needsRequest, .needsSettings, .waiting: return "Allow"
        }
    }

    var body: some View {
        SettingsRow(
            icon: iconName,
            title: title,
            description: subtitle
        ) {
            HStack(spacing: 10) {
                if state == .waiting || state == .stale {
                    PermissionPulseDot()
                }
                GlassActionButton(buttonLabel, action: action)
            }
        }
    }
}

private struct PermissionInlineCallout: View {
    let message: String
    let buttonTitle: String
    let action: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Circle()
                .fill(Color.orange.opacity(0.85))
                .frame(width: 6, height: 6)
            Text(message)
                .font(.system(size: 11.5))
                .foregroundStyle(Palette.textMuted)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 10)
            GlassActionButton(buttonTitle, action: action)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 9)
        .background(
            RoundedRectangle(cornerRadius: 7, style: .continuous)
                .fill(.ultraThinMaterial)
                .overlay(RoundedRectangle(cornerRadius: 7, style: .continuous).fill(Color.white.opacity(0.035)))
                .overlay(RoundedRectangle(cornerRadius: 7, style: .continuous).strokeBorder(Palette.border, lineWidth: 0.5))
        )
        .padding(.leading, 46)
        .padding(.trailing, 16)
        .padding(.bottom, 13)
    }
}

private struct GlassSegmentedTabs: View {
    @Binding var selection: LabsTab
    @Namespace private var tabNS

    var body: some View {
        HStack(spacing: 2) {
            ForEach(LabsTab.allCases) { tab in
                let active = selection == tab
                Button {
                    withAnimation(.spring(duration: 0.22, bounce: 0.04)) {
                        selection = tab
                    }
                } label: {
                    Text(tab.rawValue)
                        .font(.system(size: 12, weight: active ? .medium : .regular))
                        .foregroundStyle(active ? Palette.textPrimary : Palette.textMuted)
                        .padding(.horizontal, 12)
                        .padding(.vertical, 5)
                        .background {
                            if active {
                                RoundedRectangle(cornerRadius: 6, style: .continuous)
                                    .fill(.ultraThinMaterial)
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 6, style: .continuous)
                                            .fill(Color.white.opacity(0.09))
                                    )
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 6, style: .continuous)
                                            .strokeBorder(Palette.borderStrong, lineWidth: 0.5)
                                    )
                                    .matchedGeometryEffect(id: "labsTab", in: tabNS)
                            }
                        }
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
        }
        .padding(3)
        .background(
            RoundedRectangle(cornerRadius: 8, style: .continuous)
                .fill(Color.white.opacity(0.035))
                .overlay(
                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                        .strokeBorder(Palette.border, lineWidth: 0.5)
                )
        )
    }
}

private struct GlassActionButton: View {
    let title: String
    var disabled: Bool = false
    let action: () -> Void
    @State private var hovered = false

    init(_ title: String, disabled: Bool = false, action: @escaping () -> Void) {
        self.title = title
        self.disabled = disabled
        self.action = action
    }

    var body: some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(disabled ? Palette.textMuted : Palette.textPrimary)
                .padding(.horizontal, 11)
                .padding(.vertical, 5)
                .background(
                    RoundedRectangle(cornerRadius: 7, style: .continuous)
                        .fill(.ultraThinMaterial)
                        .overlay(
                            RoundedRectangle(cornerRadius: 7, style: .continuous)
                                .fill(Color.white.opacity(hovered && !disabled ? 0.12 : 0.065))
                        )
                        .overlay(
                            RoundedRectangle(cornerRadius: 7, style: .continuous)
                                .strokeBorder(
                                    LinearGradient(
                                        colors: [Color.white.opacity(0.18), Color.white.opacity(0.06)],
                                        startPoint: .top,
                                        endPoint: .bottom
                                    ),
                                    lineWidth: 0.5
                                )
                        )
                )
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(disabled)
        .onHover { hovered = $0 }
    }
}

private struct PermissionPulseDot: View {
    @State private var pulse = false

    var body: some View {
        Circle()
            .fill(Palette.accentBlue)
            .frame(width: 7, height: 7)
            .scaleEffect(pulse ? 1.25 : 0.85)
            .opacity(pulse ? 1.0 : 0.45)
            .onAppear {
                withAnimation(.easeInOut(duration: 0.75).repeatForever(autoreverses: true)) {
                    pulse = true
                }
            }
    }
}
