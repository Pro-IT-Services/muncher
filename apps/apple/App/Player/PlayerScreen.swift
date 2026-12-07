import AVKit
import SwiftUI
import UIKit.UIGestureRecognizerSubclass
import MuncherKit

/// What the player cover shows: the title playing now. The next episode replaces the screen
/// here, so the cover stays up between episodes. A phone turns sideways while it is up.
struct PlayerHost: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        ZStack {
            Color.black.ignoresSafeArea()
            if let request = app.playing {
                PlayerScreen(request: request).id(request.id)
            }
        }
        #if os(iOS)
        .onAppear { AppDelegate.lock(.landscape, turnTo: .landscape) }  // films play sideways on a phone
        .onDisappear { AppDelegate.lock(nil, turnTo: .portrait) }
        #endif
    }
}

/// The full-screen player. On Apple TV it is the system player (the Siri Remote's scrubbing,
/// the info panel), with Muncher's audio, subtitle and quality menus and Skip intro added; on
/// iPhone and iPad it is Muncher's own controls over the video, the same as the other apps.
/// Both show the next episode at the end, and the server's announcements at the top.
struct PlayerScreen: View {
    var request: PlayRequest
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var model: PlayerModel?

    var body: some View {
        ZStack {
            Color.black.ignoresSafeArea()
            if let model {
                #if os(tvOS)
                TVPlayer(model: model, menus: MenuState(model), skip: model.skippable,
                         announcing: model.announcement != nil, interactive: model.upNext == nil && model.error.isEmpty,
                         back: model.skipBackSeconds, forward: model.skipForwardSeconds)
                    .ignoresSafeArea()
                #else
                TouchPlayer(model: model) { dismiss() }
                #endif
                if !model.error.isEmpty {
                    VStack(spacing: 28) {
                        Text(model.error).font(Theme.isTV ? .title3 : .body).foregroundStyle(Theme.paper).multilineTextAlignment(.center)
                        Button("Close") { dismiss() }.buttonStyle(PillStyle(prominent: true))
                    }
                    .padding(Theme.isTV ? 60 : 28)
                    .background(Theme.surface.opacity(0.95), in: RoundedRectangle(cornerRadius: 16))
                    .padding(40)
                } else if let offer = model.upNext {
                    UpNextPanel(model: model, offer: offer)
                } else if model.start == nil {
                    ProgressView().tint(Theme.paper).controlSize(.large)
                }
            }
        }
        .preferredColorScheme(.dark)
        .onAppear {
            if model == nil, let s = app.session { model = PlayerModel(request: request, session: s, app: app) }
        }
        .task(id: model == nil) { await model?.run() }
        // The live event stream, for announcements: open while the player is.
        .task(id: model == nil) { await model?.listenForAnnouncements() }
        .onChange(of: model?.ended ?? false) { _, ended in if ended { dismiss() } }
        .onDisappear { model?.stop() }
    }
}

/// What the audio, subtitle and quality menus show; the menus are rebuilt only when it changes.
struct MenuState: Equatable {
    var streams: [MuncherKit.Stream]
    var choice: TrackChoice
    var quality: Quality
    var autoLevel: Quality?
    /// The levels offered: none above the ceiling for this connection.
    var qualities: [Quality]
    var audios: [MuncherKit.Stream] { streams.filter { $0.kind == "audio" } }
    var subtitles: [MuncherKit.Stream] { streams.filter { $0.kind == "subtitle" } }

    init(_ model: PlayerModel) {
        streams = model.streams
        choice = model.choice
        quality = model.quality
        autoLevel = model.autoLevel
        qualities = model.offeredQualities
    }

    /// "Auto", or "Auto (720p · 4 Mbit/s)": the level it plays at.
    func label(_ q: Quality) -> String {
        if q == .auto, let level = autoLevel { return "Auto (\(level.label))" }
        return q.label
    }
}

/// What is drawn over the video: the subtitles, and a short note at the top (Auto lowering the
/// quality). On Apple TV also an announcement (closed from the player's contextual button).
struct VideoOverlay: View {
    var model: PlayerModel

    var body: some View {
        ZStack(alignment: .top) {
            SubtitleLayer(model: model)
            VStack(spacing: 16) {
                #if os(tvOS)
                if let a = model.announcement { AnnouncementBanner(announcement: a) }
                #endif
                if !model.notice.isEmpty {
                    Text(model.notice)
                        .font(Theme.isTV ? .callout : .footnote)
                        .foregroundStyle(Theme.paper)
                        .padding(.horizontal, Theme.isTV ? 24 : 14)
                        .padding(.vertical, Theme.isTV ? 12 : 8)
                        .background(Theme.surface.opacity(0.9), in: Capsule())
                        .transition(.opacity)
                }
            }
            .padding(.top, Theme.isTV ? 60 : 56)
            .allowsHitTesting(false)
        }
        .animation(.easeOut(duration: 0.25), value: model.notice)
        .animation(.easeOut(duration: 0.25), value: model.announcement)
    }
}

/// An admin's message: the title in bold, the text under it; with a close button where the
/// screen is touched.
struct AnnouncementBanner: View {
    var announcement: Announcement
    var close: (() -> Void)?

    var body: some View {
        HStack(alignment: .top, spacing: Theme.isTV ? 24 : 12) {
            Image(systemName: "megaphone.fill")
                .font(Theme.isTV ? .system(size: 28) : .system(size: 16))
                .foregroundStyle(Theme.accent)
            VStack(alignment: .leading, spacing: Theme.isTV ? 6 : 3) {
                if !announcement.title.isEmpty {
                    Text(announcement.title).font(Theme.isTV ? .system(size: 28, weight: .bold) : .system(size: 15, weight: .bold))
                }
                if !announcement.body.isEmpty {
                    Text(announcement.body).font(Theme.isTV ? .system(size: 24) : .system(size: 14)).foregroundStyle(Theme.paperSoft)
                }
            }
            .foregroundStyle(Theme.paper)
            .frame(maxWidth: .infinity, alignment: .leading)
            if let close {
                Button(action: close) {
                    Image(systemName: "xmark").font(.system(size: 15, weight: .bold)).frame(width: 32, height: 32)
                }
                .foregroundStyle(Theme.paper)
                .accessibilityLabel("Close")
            }
        }
        .padding(.horizontal, Theme.isTV ? 32 : 16)
        .padding(.vertical, Theme.isTV ? 22 : 12)
        .frame(maxWidth: Theme.isTV ? 1100 : 560)
        .background(Theme.surface.opacity(0.95), in: RoundedRectangle(cornerRadius: Theme.isTV ? 20 : 14))
        .transition(.move(edge: .top).combined(with: .opacity))
    }
}

/// The end of an episode: the next one with a countdown, or "Are you still watching?".
private struct UpNextPanel: View {
    var model: PlayerModel
    var offer: UpNextOffer
    @FocusState private var primary: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.isTV ? 14 : 8) {
            if offer.asking {
                Text("Are you still watching?")
                    .font(Theme.isTV ? .system(size: 38, weight: .heavy) : .system(size: 20, weight: .heavy))
                    .foregroundStyle(Theme.paper)
                Text("Up next: \(offer.name)")
                    .font(Theme.isTV ? .system(size: 24) : .system(size: 14))
                    .foregroundStyle(Theme.paperSoft)
            } else {
                Text("Up next: \(offer.name)")
                    .font(Theme.isTV ? .system(size: 30, weight: .bold) : .system(size: 16, weight: .bold))
                    .foregroundStyle(Theme.paper)
                Text("Starts in \(offer.secondsLeft) s")
                    .font(Theme.isTV ? .system(size: 22).monospacedDigit() : .system(size: 13).monospacedDigit())
                    .foregroundStyle(Theme.quiet)
            }
            HStack(spacing: Theme.isTV ? 20 : 10) {
                Button(offer.asking ? "Yes, keep playing" : "Play now") { model.playNext() }
                    .buttonStyle(PillStyle(prominent: true))
                    .focused($primary)
                Button("Stop") { model.stopHere() }
                    .buttonStyle(PillStyle())
            }
            .padding(.top, Theme.isTV ? 10 : 4)
            #if os(tvOS)
            .focusSection()
            #endif
        }
        .lineLimit(2)
        .padding(Theme.isTV ? 40 : 18)
        .frame(maxWidth: Theme.isTV ? 760 : 420, alignment: .leading)
        .background(Theme.surface.opacity(0.95), in: RoundedRectangle(cornerRadius: Theme.isTV ? 24 : 16))
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomTrailing)
        .padding(Theme.isTV ? 80 : 24)
        .onAppear { primary = true }
        #if os(tvOS)
        .onExitCommand { model.stopHere() }
        #endif
    }
}

/// The cues showing now, in the person's subtitle look, placed and sized by the picture (not
/// the screen, which on a phone held upright is much taller).
struct SubtitleLayer: View {
    var model: PlayerModel

    var body: some View {
        let cues = model.activeCues
        let look = model.look
        GeometryReader { g in
            let r = Self.picture(in: g.size, video: model.videoSize)
            VStack(spacing: r.height * 0.006) {
                ForEach(Array(cues.enumerated()), id: \.offset) { _, cue in
                    CueText(text: cue.text, look: look, height: r.height)
                }
            }
            .frame(width: max(r.width * 0.9, min(g.size.width, 320)))
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottom)
            .padding(.bottom, r.height * look.bottomFraction + r.height * 0.04)
            .frame(width: g.size.width, height: r.height)
            .position(x: g.size.width / 2, y: r.midY)
        }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }

    /// Where a video of `video` size sits when fitted into `size` (all of it while unknown).
    static func picture(in size: CGSize, video: CGSize) -> CGRect {
        guard video.width > 0, video.height > 0, size.width > 0, size.height > 0 else { return CGRect(origin: .zero, size: size) }
        let scale = min(size.width / video.width, size.height / video.height)
        let w = video.width * scale, h = video.height * scale
        return CGRect(x: (size.width - w) / 2, y: (size.height - h) / 2, width: w, height: h)
    }
}

private struct CueText: View {
    var text: String
    var look: SubtitleLook
    var height: CGFloat

    var body: some View {
        let size = max(12, height * look.textSizeFraction)
        let c = look.textColor
        Text(text)
            .font(.system(size: size, weight: .semibold, design: design))
            .foregroundStyle(Color(red: c.red, green: c.green, blue: c.blue))
            .multilineTextAlignment(.center)
            .shadow(color: .black.opacity(look.outline ? 1 : 0.6), radius: look.outline ? 1 : 3)
            .shadow(color: .black.opacity(look.outline ? 1 : 0), radius: look.outline ? 1 : 0)
            .padding(.horizontal, look.backgroundOpacity > 0 ? size * 0.35 : 0)
            .padding(.vertical, look.backgroundOpacity > 0 ? size * 0.12 : 0)
            .background(.black.opacity(look.backgroundOpacity), in: RoundedRectangle(cornerRadius: size * 0.15))
    }

    private var design: Font.Design {
        switch look.font {
        case "serif": .serif
        case "mono": .monospaced
        default: .default
        }
    }
}

#if os(tvOS)
/// The system player, with the subtitles drawn under its controls, the audio, subtitle and quality
/// menus in its transport bar, and Skip intro (and closing an announcement) as contextual
/// actions. The remote's skip clicks jump by the person's skip lengths; any press counts as
/// someone watching.
private struct TVPlayer: UIViewControllerRepresentable {
    let model: PlayerModel
    var menus: MenuState
    var skip: Marker?
    var announcing: Bool
    /// False while the up-next panel has the focus.
    var interactive: Bool
    var back: Int
    var forward: Int

    final class Coordinator: NSObject, AVPlayerViewControllerDelegate {
        var host: UIHostingController<VideoOverlay>?
        var menus: MenuState?
        var actions: (skip: Marker?, announcing: Bool)?
        var back = 10
        var forward = 10
        weak var model: PlayerModel?

        /// The Siri Remote's click left or right skips 10 seconds (several clicks in a row come
        /// here once, as a multiple of 10); this makes each click the person's length. Moves that
        /// aren't whole skips (scrubbing) are left as they are.
        @objc(playerViewController:timeToSeekAfterUserNavigatedFromTime:toTime:)
        func playerViewController(_ playerViewController: AVPlayerViewController, timeToSeekAfterUserNavigatedFrom oldTime: CMTime, to targetTime: CMTime) -> CMTime {
            guard oldTime.isNumeric, targetTime.isNumeric else { return targetTime }
            let delta = targetTime.seconds - oldTime.seconds
            let clicks = (abs(delta) / 10).rounded()
            guard clicks >= 1, clicks <= 6, abs(abs(delta) - clicks * 10) < 0.05 else { return targetTime }
            let step = Double(delta > 0 ? forward : -back)
            if abs(step) == 10 { return targetTime }
            let duration = model?.duration ?? 0
            let to = oldTime.seconds + step * clicks
            return CMTime(seconds: max(0, duration > 0 ? min(to, duration) : to), preferredTimescale: 1000)
        }
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeUIViewController(context: Context) -> AVPlayerViewController {
        let vc = AVPlayerViewController()
        vc.player = model.player
        vc.delegate = context.coordinator
        context.coordinator.model = model
        // Lets the TV switch to the video's frame rate and dynamic range.
        vc.appliesPreferredDisplayCriteriaAutomatically = true
        let host = UIHostingController(rootView: VideoOverlay(model: model))
        host.view.backgroundColor = .clear
        if let overlay = vc.contentOverlayView {
            host.view.frame = overlay.bounds
            host.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
            overlay.addSubview(host.view)
        }
        context.coordinator.host = host
        // Any press or touch on the remote resets the episodes-in-a-row count.
        let watcher = InputWatcher()
        watcher.onInput = { [app = model.app] in app.sawInput() }
        vc.view.addGestureRecognizer(watcher)
        return vc
    }

    func updateUIViewController(_ vc: AVPlayerViewController, context: Context) {
        let c = context.coordinator
        c.back = back
        c.forward = forward
        if vc.view.isUserInteractionEnabled != interactive { vc.view.isUserInteractionEnabled = interactive }
        if c.menus != menus {
            c.menus = menus
            vc.transportBarCustomMenuItems = menuItems()
        }
        if c.actions?.skip != skip || c.actions?.announcing != announcing {
            c.actions = (skip, announcing)
            var actions: [UIAction] = []
            if let m = skip {
                actions.append(UIAction(title: PlayerModel.skipLabel(m), image: UIImage(systemName: "forward.end")) { [model] _ in model.skip(m) })
            }
            if announcing {
                actions.append(UIAction(title: "Close message", image: UIImage(systemName: "xmark")) { [model] _ in model.closeAnnouncement() })
            }
            vc.contextualActions = actions
        }
    }

    private func menuItems() -> [UIMenuElement] {
        var items: [UIMenuElement] = []
        let model = self.model, menus = self.menus
        if menus.audios.count > 1 {
            items.append(UIMenu(title: "Audio", image: UIImage(systemName: "speaker.wave.2"), options: .singleSelection, children: menus.audios.map { a in
                let on = a.id == menus.choice.audioId || (menus.choice.audioId.isEmpty && a.isDefault)
                return UIAction(title: Tracks.label(a), state: on ? .on : .off) { _ in model.choose(audio: a.id) }
            }))
        }
        if !menus.subtitles.isEmpty {
            var children = [UIAction(title: "Off", state: menus.choice.subtitleId.isEmpty ? .on : .off) { _ in model.choose(subtitle: "") }]
            children += menus.subtitles.map { s in
                UIAction(title: Tracks.label(s), state: s.id == menus.choice.subtitleId ? .on : .off) { _ in model.choose(subtitle: s.id) }
            }
            items.append(UIMenu(title: "Subtitles", image: UIImage(systemName: "captions.bubble"), options: .singleSelection, children: children))
        }
        items.append(UIMenu(title: "Quality", image: UIImage(systemName: "gearshape"), options: .singleSelection, children: menus.qualities.map { q in
            UIAction(title: menus.label(q), state: q == menus.quality ? .on : .off) { _ in model.choose(quality: q) }
        }))
        return items
    }
}

/// Sees every press and touch on the remote without taking any: it fails at once, so the
/// player gets them as before.
private final class InputWatcher: UIGestureRecognizer, UIGestureRecognizerDelegate {
    var onInput: (() -> Void)?

    init() {
        super.init(target: nil, action: nil)
        cancelsTouchesInView = false
        delaysTouchesBegan = false
        delaysTouchesEnded = false
        allowedPressTypes = [UIPress.PressType.select, .playPause, .upArrow, .downArrow, .leftArrow, .rightArrow].map { NSNumber(value: $0.rawValue) }
        allowedTouchTypes = [NSNumber(value: UITouch.TouchType.indirect.rawValue)]
        delegate = self
    }

    override func pressesBegan(_ presses: Set<UIPress>, with event: UIPressesEvent) {
        onInput?()
        state = .failed
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
        onInput?()
        state = .failed
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool { true }
}
#endif

#if os(iOS)
/// Muncher's controls over the video: tap to show or hide them; they hide by themselves after a
/// few seconds of playing. Any touch counts as someone watching.
private struct TouchPlayer: View {
    let model: PlayerModel
    var close: () -> Void
    @Environment(AppModel.self) private var app
    @State private var chrome = true
    @State private var lastTouch = Date()
    /// Where the slider is while it is dragged (seconds).
    @State private var scrub: Double?

    var body: some View {
        ZStack {
            VideoSurface(player: model.player).ignoresSafeArea()
            VideoOverlay(model: model).ignoresSafeArea()
            Color.clear
                .contentShape(Rectangle())
                .ignoresSafeArea()
                .onTapGesture { chrome.toggle(); touched() }
            let ending = model.upNext != nil
            if chrome, !ending { controls.transition(.opacity) }
            if let m = model.skippable, !ending {
                Button(PlayerModel.skipLabel(m)) { model.skip(m); touched() }
                    .buttonStyle(PillStyle(prominent: true))
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomTrailing)
                    .padding(.trailing, 20)
                    .padding(.bottom, chrome ? 96 : 32)
            }
            if let a = model.announcement {
                AnnouncementBanner(announcement: a) { model.closeAnnouncement(); touched() }
                    .padding(.horizontal, 20)
                    .padding(.top, chrome ? 64 : 12)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
            }
        }
        .onChange(of: model.start == nil) { _, waiting in if !waiting { lastTouch = Date() } }
        .animation(.easeOut(duration: 0.2), value: chrome)
        .animation(.easeOut(duration: 0.25), value: model.announcement)
        .statusBarHidden(!chrome)
        .persistentSystemOverlays(.hidden)
        .task {
            // Hide the controls after 4 s of playing without a touch.
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(500))
                if chrome, scrub == nil, model.playing, Date().timeIntervalSince(lastTouch) > 4 { chrome = false }
            }
        }
    }

    private var controls: some View {
        ZStack {
            LinearGradient(colors: [.black.opacity(0.7), .clear, .clear, .black.opacity(0.75)], startPoint: .top, endPoint: .bottom)
                .ignoresSafeArea()
                .allowsHitTesting(false)
            VStack {
                topBar
                Spacer()
                centre
                Spacer()
                bottomBar
            }
            .padding(.horizontal, 20)
            .padding(.vertical, 12)
        }
    }

    private var topBar: some View {
        HStack(spacing: 18) {
            Button(action: close) { Image(systemName: "xmark").font(.system(size: 20, weight: .semibold)).frame(width: 44, height: 44) }
                .accessibilityLabel("Close")
            Text(model.title).font(.headline).lineLimit(1)
            Spacer()
            tracksMenu
            qualityMenu
            RoutePicker().frame(width: 44, height: 44)
        }
        .foregroundStyle(Theme.paper)
    }

    @ViewBuilder private var tracksMenu: some View {
        let state = MenuState(model)
        if state.audios.count > 1 || !state.subtitles.isEmpty {
            Menu {
                if state.audios.count > 1 {
                    Section("Audio") {
                        ForEach(state.audios) { a in
                            Toggle(Tracks.label(a), isOn: Binding(get: { a.id == state.choice.audioId || (state.choice.audioId.isEmpty && a.isDefault) },
                                                                  set: { _ in model.choose(audio: a.id); touched() }))
                        }
                    }
                }
                if !state.subtitles.isEmpty {
                    Section("Subtitles") {
                        Toggle("Off", isOn: Binding(get: { state.choice.subtitleId.isEmpty }, set: { _ in model.choose(subtitle: ""); touched() }))
                        ForEach(state.subtitles) { s in
                            Toggle(Tracks.label(s), isOn: Binding(get: { s.id == state.choice.subtitleId }, set: { _ in model.choose(subtitle: s.id); touched() }))
                        }
                    }
                }
            } label: {
                Image(systemName: "captions.bubble").font(.system(size: 20, weight: .semibold)).frame(width: 44, height: 44)
            }
            .accessibilityLabel("Audio and subtitles")
        }
    }

    private var qualityMenu: some View {
        let state = MenuState(model)
        return Menu {
            Section("Quality") {
                ForEach(state.qualities) { q in
                    Toggle(state.label(q), isOn: Binding(get: { q == state.quality }, set: { _ in model.choose(quality: q); touched() }))
                }
            }
        } label: {
            Image(systemName: "gearshape").font(.system(size: 20, weight: .semibold)).frame(width: 44, height: 44)
        }
        .accessibilityLabel("Quality")
    }

    /// A touch: keeps the controls up, and tells the app someone is watching.
    private func touched() {
        lastTouch = Date()
        app.sawInput()
    }

    private var centre: some View {
        let back = model.skipBackSeconds, forward = model.skipForwardSeconds
        return HStack(spacing: 56) {
            round("Back \(back) seconds", 30) { model.skipBack() } icon: { SkipIcon(forward: false, seconds: back, size: 30) }
            round(model.playing ? "Pause" : "Play", 44) { model.togglePlay() } icon: {
                Image(systemName: model.playing ? "pause.fill" : "play.fill").font(.system(size: 44, weight: .semibold))
            }
            round("Forward \(forward) seconds", 30) { model.skipForward() } icon: { SkipIcon(forward: true, seconds: forward, size: 30) }
        }
        .foregroundStyle(Theme.paper)
    }

    private func round<Icon: View>(_ label: String, _ size: CGFloat, action: @escaping () -> Void, @ViewBuilder icon: () -> Icon) -> some View {
        Button {
            action()
            touched()
        } label: {
            icon().frame(width: size * 1.8, height: size * 1.8)
        }
        .accessibilityLabel(label)
    }

    private var bottomBar: some View {
        let shown = scrub ?? model.position
        let total = max(model.duration, 1)
        return VStack(spacing: 4) {
            Slider(value: Binding(get: { min(shown, total) }, set: { scrub = $0; touched() }), in: 0...total) { editing in
                if !editing, let s = scrub {
                    model.seek(to: s)
                    scrub = nil
                }
            }
            .tint(Theme.accent)
            .overlay(alignment: .topLeading) {
                // While the slider is dragged: the picture at that place, above it.
                if let s = scrub, let tp = model.start?.trickplay {
                    GeometryReader { g in
                        let w = SeekPreview.width, h = SeekPreview.height(tp)
                        let x = min(max(g.size.width * min(s / total, 1), w / 2), g.size.width - w / 2)
                        SeekPreview(model: model, tp: tp, ms: Int64(s * 1000))
                            .position(x: x, y: -(h + 24) / 2 - 8)
                    }
                    .allowsHitTesting(false)
                }
            }
            HStack {
                Text(Format.clock(Int64(shown * 1000)))
                Spacer()
                if model.duration > 0 { Text("-" + Format.clock(Int64((model.duration - shown) * 1000))) }
            }
            .font(.caption.monospacedDigit())
            .foregroundStyle(Theme.paperSoft)
        }
    }
}

/// The skip arrow with its length: the system's numbered symbol where there is one, else the
/// plain arrow with the number in it.
private struct SkipIcon: View {
    var forward: Bool
    var seconds: Int
    var size: CGFloat

    private static let numbered: Set<Int> = [5, 10, 15, 30, 45, 60]

    var body: some View {
        let base = forward ? "goforward" : "gobackward"
        if Self.numbered.contains(seconds) {
            Image(systemName: "\(base).\(seconds)").font(.system(size: size, weight: .semibold))
        } else {
            ZStack {
                Image(systemName: base).font(.system(size: size, weight: .semibold))
                Text("\(seconds)").font(.system(size: size * 0.34, weight: .bold)).offset(y: size * 0.06)
            }
        }
    }
}

/// The picture at a place in the video, cut from the server's preview sheets, with its time.
private struct SeekPreview: View {
    let model: PlayerModel
    let tp: Trickplay
    let ms: Int64
    @State private var sheet: (path: String, image: CGImage)?

    static let width: CGFloat = 192
    static func height(_ tp: Trickplay) -> CGFloat { width * CGFloat(tp.height) / CGFloat(max(tp.width, 1)) }

    var body: some View {
        let tile = tp.tile(atMs: ms)
        VStack(spacing: 4) {
            ZStack {
                Theme.surface
                if let tile, let sheet, sheet.path == tile.sheet,
                   let cut = sheet.image.cropping(to: CGRect(x: tile.col * tp.width, y: tile.row * tp.height, width: tp.width, height: tp.height)) {
                    Image(decorative: cut, scale: 1).resizable()
                }
            }
            .frame(width: Self.width, height: Self.height(tp))
            .clipShape(RoundedRectangle(cornerRadius: 8))
            .overlay(RoundedRectangle(cornerRadius: 8).stroke(Theme.paper.opacity(0.6), lineWidth: 1))
            Text(Format.clock(ms)).font(.caption.monospacedDigit().weight(.semibold)).foregroundStyle(Theme.paper)
        }
        .task(id: tile?.sheet) {
            guard let path = tile?.sheet, sheet?.path != path, let image = await model.previewSheet(path) else { return }
            sheet = (path, image)
        }
    }
}

/// The video itself, scaled to fit.
private struct VideoSurface: UIViewRepresentable {
    let player: AVPlayer

    final class Surface: UIView {
        override static var layerClass: AnyClass { AVPlayerLayer.self }
        var playerLayer: AVPlayerLayer { layer as! AVPlayerLayer }
    }

    func makeUIView(context: Context) -> Surface {
        let v = Surface()
        v.backgroundColor = .black
        v.playerLayer.videoGravity = .resizeAspect
        v.playerLayer.player = player
        return v
    }

    func updateUIView(_ v: Surface, context: Context) {
        if v.playerLayer.player !== player { v.playerLayer.player = player }
    }
}

/// AirPlay.
private struct RoutePicker: UIViewRepresentable {
    func makeUIView(context: Context) -> AVRoutePickerView {
        let v = AVRoutePickerView()
        v.tintColor = UIColor(Theme.paper)
        v.activeTintColor = UIColor(Theme.accent)
        v.prioritizesVideoDevices = true
        return v
    }

    func updateUIView(_ v: AVRoutePickerView, context: Context) {}
}
#endif
