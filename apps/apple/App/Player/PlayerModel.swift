import AVFoundation
import SwiftUI
import MuncherKit

/// One title playing: asks the server how to play it (the file as it is, remuxed or converted,
/// from this device's profile), plays that in AVPlayer, keeps the server told where we are, and
/// ends the server's stream when the player closes. Subtitles the server sends as WebVTT are
/// drawn by the app in the person's subtitle look.
@Observable
final class PlayerModel {
    let request: PlayRequest
    let session: Session
    let app: AppModel
    let player = AVPlayer()

    private(set) var item: ItemDetail?
    private(set) var start: PlaybackStart?
    private(set) var choice = TrackChoice(audioId: "", subtitleId: "")
    private(set) var cues: [Cue] = []
    /// Seconds.
    private(set) var position: Double
    private(set) var duration: Double = 0
    /// The picture's size, zero until it is known; subtitles are sized to the picture.
    private(set) var videoSize: CGSize = .zero
    private(set) var playing = false
    /// Set when the player is done (the title ended with nothing to play next, or Stop); the
    /// screen closes.
    private(set) var ended = false
    /// The next episode offered at the end, with the countdown or the "Are you still watching?"
    /// question.
    private(set) var upNext: UpNextOffer?
    /// An admin's message, shown at the top for 20 seconds.
    private(set) var announcement: Announcement?
    var error = ""
    /// The quality the person chose, remembered on this device.
    private(set) var quality = Quality.named(UserDefaults.standard.string(forKey: PlayerModel.qualityKey))
    /// Auto: the level the stream is at (where the server started it, or where Auto stepped
    /// down to); nil until the server has said.
    private(set) var autoLevel: Quality?
    /// A short note over the video, such as Auto lowering the quality.
    private(set) var notice = ""

    @ObservationIgnored private var timeObserver: Any?
    @ObservationIgnored private var endObserver: NSObjectProtocol?
    @ObservationIgnored private var lastReport = Date()
    @ObservationIgnored private var stopped = false
    /// Bumped by every start, so an answer that arrives after a newer start is dropped.
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var stalls = StallWatch()
    @ObservationIgnored private var noticeGeneration = 0
    @ObservationIgnored private var announcementGeneration = 0
    /// Set once the title was reported finished (the end, or credits skipped to it).
    @ObservationIgnored private var finished = false
    @ObservationIgnored private var countdown: Task<Void, Never>?
    /// Seek preview sheets already loaded, by path.
    @ObservationIgnored private var sheets: [String: CGImage] = [:]

    static let qualityKey = "muncher.quality"

    init(request: PlayRequest, session: Session, app: AppModel) {
        self.request = request
        self.session = session
        self.app = app
        position = Double(request.startMs) / 1000
        try? AVAudioSession.sharedInstance().setCategory(.playback, mode: .moviePlayback)
        // The app chooses tracks itself (the person's preferences, the title page's choice).
        player.appliesMediaSelectionCriteriaAutomatically = false
        timeObserver = player.addPeriodicTimeObserver(forInterval: CMTime(value: 1, timescale: 10), queue: .main) { [weak self] time in
            MainActor.assumeIsolated { self?.tick(time) }
        }
        endObserver = NotificationCenter.default.addObserver(forName: AVPlayerItem.didPlayToEndTimeNotification, object: nil, queue: .main) { [weak self] note in
            let ended = (note.object as AnyObject?).map(ObjectIdentifier.init)
            MainActor.assumeIsolated {
                guard let self, let current = self.player.currentItem, ended == ObjectIdentifier(current) else { return }
                Task { await self.finish() }
            }
        }
    }

    var client: MuncherClient { session.client }

    /// The version chosen on the title's page, else the first.
    var version: Version? {
        guard let item else { return nil }
        return item.versions.first { $0.id == request.versionId } ?? item.versions.first
    }

    var streams: [MuncherKit.Stream] { version?.streams ?? [] }

    /// "Heat", or "S1 E3 · Title" for an episode.
    var title: String {
        guard let item else { return "" }
        if item.kind == "episode", let e = item.indexNumber {
            let code = item.parentIndexNumber.map { "S\($0) E\(e)" } ?? "E\(e)"
            return item.title.isEmpty ? code : "\(code) · \(item.title)"
        }
        return item.title
    }

    /// The skip buttons' and keys' lengths, from the person's preferences.
    var skipBackSeconds: Int { session.prefs?.skipBackSeconds ?? 10 }
    var skipForwardSeconds: Int { session.prefs?.skipForwardSeconds ?? 10 }

    /// The levels offered here: none above the admin's ceiling for this connection.
    var offeredQualities: [Quality] { Quality.offered(ceiling: session.prefs?.qualityCeiling ?? "") }

    var look: SubtitleLook { SubtitleLook(session.prefs?.effectiveSubtitleStyle ?? SubtitleStyle()) }

    var activeCues: [Cue] { WebVTT.active(cues, at: position) }

    /// The intro, recap or credits the player is in, if it can be skipped.
    var skippable: Marker? {
        let ms = Int64(position * 1000)
        return start?.markers.first { m in
            switch m.kind {
            case "intro", "recap": ms >= m.startMs && ms < m.endMs - 1500
            case "credits": ms >= m.startMs && ms < m.endMs
            default: false
            }
        }
    }

    static func skipLabel(_ m: Marker) -> String {
        switch m.kind {
        case "credits": "Skip credits"
        case "recap": "Skip recap"
        default: "Skip intro"
        }
    }

    // MARK: starting

    func run() async {
        do {
            let detail = try await client.item(request.itemId)
            item = detail
            if session.prefs == nil { session.prefs = try? await client.prefs() }
            // A level saved here that is now above the ceiling: Auto instead (not saved).
            if !offeredQualities.contains(quality) { quality = .auto }
            // Tracks chosen on the title's page, else the person's preferred ones.
            let fallback = Tracks.defaults(streams, prefs: session.prefs)
            await begin(at: request.startMs, TrackChoice(audioId: request.audioId ?? fallback.audioId, subtitleId: request.subtitleId ?? fallback.subtitleId))
        } catch is CancellationError {
        } catch {
            self.error = "Can't load this title: \(error.localizedDescription)"
        }
    }

    /// Asks the server for a stream with these tracks and plays it from `ms`. Changing tracks
    /// starts again, since the server may have to convert differently.
    func begin(at ms: Int64, _ tracks: TrackChoice) async {
        generation += 1
        let gen = generation
        if let previous = start {
            let c = client
            Task { try? await c.stopPlayback(playId: previous.playId, sessionId: previous.sessionId, positionMs: ms) }
        }
        start = nil
        cues = []
        player.pause()
        let wanted = PlaybackRequest(
            versionId: version?.id,
            audioStreamId: tracks.audioId.nilIfBlank,
            subtitleStreamId: tracks.subtitleId.nilIfBlank,
            startMs: ms,
            profile: DeviceCaps.profile(),
            quality: requested
        )
        let s: PlaybackStart
        do {
            s = try await client.startPlayback(request.itemId, wanted)
        } catch {
            if gen == generation, !(error is CancellationError) { self.error = "Muncher can't play this: \(error.localizedDescription)" }
            return
        }
        guard gen == generation, !stopped, let url = client.resolve(s.url) else {
            let c = client
            Task { try? await c.stopPlayback(playId: s.playId, sessionId: s.sessionId, positionMs: ms) }
            return
        }
        start = s
        choice = tracks
        error = ""
        // Auto shows the level the server started at, and steps down from there.
        if quality == .auto, let level = Quality.level(s.quality) { autoLevel = level }
        if s.durationMs > 0 { duration = Double(s.durationMs) / 1000 }

        let playerItem = AVPlayerItem(asset: AVURLAsset(url: url, options: assetOptions(url)))
        playerItem.externalMetadata = metadata()
        player.replaceCurrentItem(with: playerItem)

        // Wait until the stream can be read, then seek (HLS streams have the whole timeline).
        while playerItem.status == .unknown, gen == generation {
            try? await Task.sleep(for: .milliseconds(50))
        }
        guard gen == generation else { return }
        if playerItem.status == .failed {
            error = "Playback stopped: \(playerItem.error?.localizedDescription ?? "the stream can't be read")"
            return
        }
        if ms > 0 { await player.seek(to: CMTime(value: ms, timescale: 1000), toleranceBefore: .zero, toleranceAfter: .zero) }
        guard gen == generation else { return }
        lastReport = Date()
        stalls.started(at: Self.clock)
        player.play()

        let subtitle = streams.first { $0.id == tracks.subtitleId }
        let audio = streams.first { $0.id == tracks.audioId }
        await chooseInFile(playerItem, audio: audio, subtitle: s.subtitle?.mode == "embedded" ? subtitle : nil)
        if let sub = s.subtitle, sub.mode == "vtt", let path = sub.url, let text = try? await client.text(path), gen == generation {
            cues = WebVTT.parse(text)
        }
    }

    /// The sign-in for the stream: the Authorization header, and the session cookie the server
    /// also accepts (for the playlist's segment requests).
    private func assetOptions(_ url: URL) -> [String: Any] {
        var options: [String: Any] = [:]
        if let auth = client.authorization { options["AVURLAssetHTTPHeaderFieldsKey"] = ["Authorization": auth] }
        if let token = client.token, let host = url.host(),
           let cookie = HTTPCookie(properties: [.name: "muncher_session", .value: token, .domain: host, .path: "/"]) {
            options[AVURLAssetHTTPCookiesKey] = [cookie]
        }
        return options
    }

    /// The title in the Apple TV's info panel and the system's Now Playing.
    private func metadata() -> [AVMetadataItem] {
        func entry(_ id: AVMetadataIdentifier, _ value: String) -> AVMetadataItem {
            let m = AVMutableMetadataItem()
            m.identifier = id
            m.value = value as NSString
            m.extendedLanguageTag = "und"
            return m
        }
        var items = [entry(.commonIdentifierTitle, title)]
        if let overview = item?.overview.nilIfBlank { items.append(entry(.commonIdentifierDescription, overview)) }
        return items
    }

    /// Picks the audio and subtitle tracks inside the file (when it plays as it is and has
    /// several); subtitles the server sends separately are drawn by the app instead.
    private func chooseInFile(_ playerItem: AVPlayerItem, audio: MuncherKit.Stream?, subtitle: MuncherKit.Stream?) async {
        let asset = playerItem.asset
        if let audio, let group = try? await asset.loadMediaSelectionGroup(for: .audible), group.options.count > 1,
           let option = group.options.first(where: { Self.sameLanguage($0, audio.language) }) {
            playerItem.select(option, in: group)
        }
        if let group = try? await asset.loadMediaSelectionGroup(for: .legible) {
            let option = subtitle.flatMap { s in group.options.first { Self.sameLanguage($0, s.language) && ($0.hasMediaCharacteristic(.containsOnlyForcedSubtitles) == s.forced) } ?? group.options.first { Self.sameLanguage($0, s.language) } }
            playerItem.select(option, in: group)
        }
    }

    private static func sameLanguage(_ option: AVMediaSelectionOption, _ code: String) -> Bool {
        guard !code.isEmpty, let tag = option.extendedLanguageTag ?? option.locale?.identifier else { return false }
        let a = Tracks.languageName(code), b = Tracks.languageName(String(tag.prefix { $0 != "-" && $0 != "_" }))
        return !a.isEmpty && a == b
    }

    // MARK: while playing

    private func tick(_ time: CMTime) {
        guard time.isNumeric else { return }
        // A jump (the person moved in the video) makes the player wait for data; that isn't a stall.
        if abs(time.seconds - position) > 1.5 { stalls.started(at: Self.clock) }
        position = time.seconds
        if let d = player.currentItem?.duration, d.isNumeric, d.seconds > 0 { duration = d.seconds }
        if let size = player.currentItem?.presentationSize, size.width > 0, size != videoSize { videoSize = size }
        playing = player.timeControlStatus != .paused
        let waiting = player.timeControlStatus == .waitingToPlayAtSpecifiedRate && player.reasonForWaitingToPlay == .toMinimizeStalls
        if quality == .auto, start != nil, stalls.update(waiting: waiting, at: Self.clock) { lowerAuto() }
        if playing, start != nil, Date().timeIntervalSince(lastReport) >= 10 {
            lastReport = Date()
            report()
        }
    }

    private func report() {
        let c = client, id = request.itemId, at = Int64(position * 1000), dur = Int64(duration * 1000)
        Task { try? await c.reportProgress(id, positionMs: at, durationMs: dur > 0 ? dur : nil) }
    }

    func togglePlay() {
        if player.timeControlStatus == .paused { player.play() } else { player.pause() }
        playing = player.timeControlStatus != .paused
    }

    func seek(to seconds: Double) {
        let t = max(0, duration > 0 ? min(seconds, duration) : seconds)
        position = t
        player.seek(to: CMTime(seconds: t, preferredTimescale: 1000), toleranceBefore: .zero, toleranceAfter: .zero)
    }

    /// Skips an intro, recap or credits; credits that run to the end finish the title.
    func skip(_ marker: Marker) {
        if UpNext.skipsToEnd(marker, durationMs: durationMs) {
            Task { await finish() }
        } else {
            seek(to: Double(marker.endMs) / 1000)
        }
    }

    /// The skip-back and skip-forward buttons and keys.
    func skipBack() { seek(to: position - Double(skipBackSeconds)) }
    func skipForward() { seek(to: position + Double(skipForwardSeconds)) }

    private var durationMs: Int64 {
        if let s = start, s.durationMs > 0 { return s.durationMs }
        return Int64(duration * 1000)
    }

    /// Another audio or subtitle track ("" turns subtitles off): starts again from here.
    func choose(audio: String? = nil, subtitle: String? = nil) {
        let next = TrackChoice(audioId: audio ?? choice.audioId, subtitleId: subtitle ?? choice.subtitleId)
        guard next != choice else { return }
        let at = Int64(position * 1000)
        Task { await begin(at: at, next) }
    }

    /// Another quality: starts again from here at that level, and is remembered for the next
    /// film. Auto carries on from the level playing now and steps down from there.
    func choose(quality next: Quality) {
        UserDefaults.standard.set(next.id, forKey: Self.qualityKey)
        let playing = streamLevel
        quality = next
        stalls.reset(at: Self.clock)
        if next == .auto {
            autoLevel = playing
            return
        }
        autoLevel = nil
        guard next != playing else { return }
        let at = Int64(position * 1000)
        Task { await begin(at: at, choice) }
    }

    /// What the server is asked for: the chosen level, or where Auto has got to (nothing at
    /// first, so the server starts at the person's default).
    var requested: Quality? { quality == .auto ? autoLevel : quality }

    /// The level the stream plays at, as far as is known.
    private var streamLevel: Quality? { Quality.level(start?.quality) ?? requested }

    /// Auto: the stream keeps stalling, so ask for less, sized by the speed AVPlayer measured.
    private func lowerAuto() {
        stalls.reset(at: Self.clock)
        let measured = player.currentItem?.accessLog()?.events.last?.observedBitrate
        guard let next = Quality.lower(than: autoLevel, measuredBps: measured) else { return }
        autoLevel = next
        show("Slow connection: now \(next.label)")
        let at = Int64(position * 1000)
        Task { await begin(at: at, choice) }
    }

    private func show(_ text: String) {
        noticeGeneration += 1
        let gen = noticeGeneration
        notice = text
        Task {
            try? await Task.sleep(for: .seconds(6))
            if gen == noticeGeneration { notice = "" }
        }
    }

    /// A sheet of seek preview pictures (loaded once, with the sign-in).
    func previewSheet(_ path: String) async -> CGImage? {
        if let s = sheets[path] { return s }
        guard let url = client.resolve(path), let data = try? await client.data(url),
              let image = UIImage(data: data)?.cgImage else { return nil }
        sheets[path] = image
        return image
    }

    // MARK: the end, and the next episode

    /// The title is over (it ended, or credits were skipped to the end): reports it finished,
    /// then offers the show's next episode, or closes.
    func finish() async {
        guard !finished, !stopped else { return }
        finished = true
        let end = durationMs > 0 ? durationMs : Int64(position * 1000)
        let c = client, id = request.itemId
        _ = try? await c.reportProgress(id, positionMs: end, durationMs: end)
        guard !stopped else { return }
        var show: ItemDetail?
        if item?.kind == "episode", let showId = item?.show?.id { show = try? await c.item(showId) }
        if let next = UpNext.next(after: id, show: show), !stopped {
            let ask = UpNext.asks(inARow: app.episodesInARow, after: session.prefs?.stillWatchingAfter ?? 3)
            if ask { player.pause() }
            upNext = UpNextOffer(card: next, asking: ask, secondsLeft: UpNext.countdown)
            if !ask { startCountdown() }
            return
        }
        ended = true
    }

    private func startCountdown() {
        countdown?.cancel()
        countdown = Task { [weak self] in
            while let self, let offer = self.upNext, !offer.asking {
                if offer.secondsLeft <= 0 {
                    self.playNext(byCountdown: true)
                    return
                }
                try? await Task.sleep(for: .seconds(1))
                if Task.isCancelled { return }
                self.upNext?.secondsLeft -= 1
            }
        }
    }

    /// Plays the offered episode: "Play now", "Yes, keep playing", or the countdown running out.
    func playNext(byCountdown: Bool = false) {
        guard let next = upNext?.card else { return }
        countdown?.cancel()
        app.play(next.id, from: next.played ? 0 : next.positionMs, byCountdown: byCountdown)
    }

    /// "Stop": leaves the player.
    func stopHere() {
        countdown?.cancel()
        upNext = nil
        ended = true
    }

    // MARK: announcements

    /// Keeps the server's event stream open while the player is (cancel the task to close it),
    /// and shows the announcements it brings. Starts again 5 seconds after it drops.
    func listenForAnnouncements() async {
        while !Task.isCancelled {
            if let request = client.eventsRequest() {
                do {
                    let (bytes, response) = try await URLSession.shared.bytes(for: request)
                    if (response as? HTTPURLResponse)?.statusCode == 200 {
                        var lines = LineSplitter()
                        var parser = EventStreamParser()
                        for try await byte in bytes {
                            guard let line = lines.feed(byte), let event = parser.feed(line) else { continue }
                            if let a = Announcement.from(event) { show(a) }
                        }
                    }
                } catch {}
            }
            try? await Task.sleep(for: .seconds(5))
        }
    }

    private func show(_ a: Announcement) {
        announcementGeneration += 1
        let gen = announcementGeneration
        announcement = a
        Task {
            try? await Task.sleep(for: .seconds(20))
            if gen == announcementGeneration { announcement = nil }
        }
    }

    func closeAnnouncement() {
        announcementGeneration += 1
        announcement = nil
    }

    /// Seconds on a clock that doesn't jump.
    private static var clock: Double { ProcessInfo.processInfo.systemUptime }

    /// Leaving the player: saves where we are and ends the server's stream.
    func stop() {
        guard !stopped else { return }
        stopped = true
        generation += 1
        countdown?.cancel()
        let now = player.currentTime()
        let at = Int64((now.isNumeric ? now.seconds : position) * 1000)
        player.pause()
        player.replaceCurrentItem(with: nil)
        if let timeObserver { player.removeTimeObserver(timeObserver) }
        if let endObserver { NotificationCenter.default.removeObserver(endObserver) }
        timeObserver = nil
        endObserver = nil
        guard let s = start else { return }
        // A finished title was already reported at its end; don't move it back.
        let c = client, id = request.itemId, dur = s.durationMs, session = session, done = finished
        Task {
            if !done { _ = try? await c.reportProgress(id, positionMs: at, durationMs: dur > 0 ? dur : nil) }
            try? await c.stopPlayback(playId: s.playId, sessionId: s.sessionId, positionMs: at)
            session.progressSaved += 1
        }
    }
}

/// The next episode offered when one ends.
struct UpNextOffer: Equatable {
    var card: Card
    /// "Are you still watching?" instead of the countdown; the player is paused.
    var asking: Bool
    var secondsLeft: Int

    /// "S1 E2 · Title".
    var name: String {
        [Format.episodeCode(card), card.title.nilIfBlank].compactMap { $0 }.joined(separator: " · ")
    }
}
