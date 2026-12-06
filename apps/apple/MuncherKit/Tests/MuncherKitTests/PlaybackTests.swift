import Foundation
import Testing
@testable import MuncherKit

struct TracksTests {
    let streams = [
        Stream(id: "a1", kind: "audio", language: "eng", isDefault: true, codec: "eac3", channels: 6),
        Stream(id: "a2", kind: "audio", language: "slo", title: "Slovak (dabing)", codec: "ac3", channels: 2),
        Stream(id: "s1", kind: "subtitle", language: "eng"),
        Stream(id: "s2", kind: "subtitle", language: "slo", title: "Slovak (Forced)", forced: true),
        Stream(id: "s3", kind: "subtitle", language: "slk"),
    ]

    func prefs(audio: String = "", sub: String = "", mode: String = "") -> Prefs {
        var p = Prefs()
        p.audioLanguage = audio; p.subtitleLanguage = sub; p.subtitleMode = mode
        return p
    }

    @Test func noPrefsKeepsTheFilesAudioAndShowsForcedSubtitles() {
        // No forced track in the default audio's language (English), so any forced one.
        #expect(Tracks.defaults(streams, prefs: nil) == TrackChoice(audioId: "", subtitleId: "s2"))
        #expect(Tracks.defaults(Array(streams.prefix(3)), prefs: nil) == TrackChoice(audioId: "", subtitleId: ""))
    }

    @Test func forcedSubtitlesFollowTheChosenAudio() {
        #expect(Tracks.defaults(streams, prefs: prefs(audio: "slk")) == TrackChoice(audioId: "a2", subtitleId: "s2"))
    }

    @Test func alwaysPrefersTheSubtitleLanguage() {
        #expect(Tracks.defaults(streams, prefs: prefs(sub: "slk", mode: "always")).subtitleId == "s3")
        #expect(Tracks.defaults(streams, prefs: prefs(mode: "always")).subtitleId == "s1")
        #expect(Tracks.defaults(streams, prefs: prefs(audio: "slo", mode: "off")).subtitleId == "")
    }

    @Test func labels() {
        #expect(Tracks.label(streams[0]) == "English, 5.1")
        #expect(Tracks.label(streams[1]) == "Slovak, dabing, stereo")
        #expect(Tracks.label(streams[3]) == "Slovak, forced")
        #expect(Tracks.label(Stream(id: "x", kind: "subtitle")) == "Subtitles")
        #expect(Tracks.languageName("ger") == "German")
        #expect(Tracks.languageName("und") == "")
        #expect(Tracks.languageName("qqq") == "QQQ")
    }

    @Test func choiceLine() {
        #expect(Details.choiceLine(streams, audioId: "", subtitleId: "s2") == "English, 5.1  ·  Slovak, forced subtitles")
        #expect(Details.choiceLine(streams, audioId: "a2", subtitleId: "") == "Slovak, dabing, stereo  ·  No subtitles")
    }
}

struct WebVTTTests {
    @Test func parsesCuesAndDropsStyling() {
        let vtt = """
        WEBVTT
        X-TIMESTAMP-MAP=LOCAL:00:00:00.000,MPEGTS:0

        STYLE
        ::cue { color: red }

        NOTE a comment --> with an arrow

        1
        00:00:02.500 --> 00:00:04.000 align:start line:90%
        <i>Hello</i> &amp; <c.yellow>welcome</c>

        01:02:03.250 --> 01:02:05.000
        Two
        lines

        00:01.000 --> 00:02.000
        Short &lt;3
        """
        let cues = WebVTT.parse(vtt.replacingOccurrences(of: "\n", with: "\r\n"))
        #expect(cues == [
            Cue(start: 1, end: 2, text: "Short <3"),
            Cue(start: 2.5, end: 4, text: "Hello & welcome"),
            Cue(start: 3723.25, end: 3725, text: "Two\nlines"),
        ])
        #expect(WebVTT.active(cues, at: 3).map(\.text) == ["Hello & welcome"])
        #expect(WebVTT.active(cues, at: 4).isEmpty)
    }

    @Test func seconds() {
        #expect(WebVTT.seconds("00:00:01.500") == 1.5)
        #expect(WebVTT.seconds("02:03.000") == 123)
        #expect(WebVTT.seconds("1:00:00,5") == 3600.5)
        #expect(WebVTT.seconds("12") == nil)
        #expect(WebVTT.seconds("a:b") == nil)
    }
}

struct LookTests {
    @Test func clampsAndMaps() {
        var s = SubtitleStyle()
        s.size = 400; s.position = -3; s.color = "yellow"; s.background = 60; s.font = "comic"
        let look = SubtitleLook(s)
        #expect(look.textSizeFraction == SubtitleLook.normalSize * 2)
        #expect(look.bottomFraction == 0)
        #expect(look.textColor.red == 1 && look.textColor.blue == 0x4D / 255.0)
        #expect(look.backgroundOpacity == 0.6)
        #expect(look.font == "sans")
        #expect(SubtitleLook(SubtitleStyle()) == SubtitleLook(SubtitleStyle()))
    }
}

struct ProfileTests {
    @Test func appleTVOnAnHDRScreen() {
        let p = AppleProfile.build(name: "Apple TV", caps: AppleCapabilities(hevc: true, av1: false, screenHdr: ["Dolby Vision", "HDR10"], screenWidth: 3840, screenHeight: 2160))
        #expect(p.containers == ["mp4", "mov"])
        #expect(p.video["hevc"]?.hdr == ["HDR10", "Dolby Vision"])
        #expect(p.video["av1"] == nil)
        #expect(p.hlsVideo == ["h264", "hevc"])
        #expect(p.audio["eac3"]?.maxChannels == 8)
        #expect(p.textSubtitles && !p.imageSubtitles && p.audioTrackSwitch)
    }

    @Test func phoneWithAV1AndNoHDR() {
        let p = AppleProfile.build(name: "iPhone", caps: AppleCapabilities(hevc: true, av1: true, screenHdr: [], screenWidth: 2622, screenHeight: 1206))
        #expect(p.video["hevc"]?.hdr == nil)
        #expect(p.video["av1"] != nil)
        #expect(p.hlsVideo == ["h264", "hevc", "av1"])
        #expect(p.video["h264"]?.maxWidth == 3840)
    }

    @Test func encodesTheWayTheServerReadsIt() throws {
        let p = AppleProfile.build(name: "x", caps: AppleCapabilities(hevc: false))
        let json = try JSONSerialization.jsonObject(with: JSONEncoder().encode(p)) as! [String: Any]
        #expect(json["hlsVideo"] as? [String] == ["h264"])
        #expect(json["textSubtitles"] as? Bool == true)
        #expect((json["video"] as? [String: Any])?["h264"] != nil)
    }
}

struct FormatTests {
    @Test func durations() {
        #expect(Format.duration(45_000) == "45 s")
        #expect(Format.duration(23 * 60_000) == "23 min")
        #expect(Format.duration(69 * 60_000) == "1 h 09 min")
        #expect(Format.clock(3_733_000) == "1:02:13")
        #expect(Format.clock(245_000) == "4:05")
    }

    @Test func cardLines() {
        var ep = Card(id: "e", kind: "episode")
        ep.parentIndexNumber = 2; ep.indexNumber = 4; ep.runtimeMs = 30 * 60_000; ep.positionMs = 7 * 60_000
        #expect(Format.cardLine(ep) == "S2 E4, 23 min left")
        #expect(abs(Format.progress(ep) - 7.0 / 30) < 1e-9)
        var movie = Card(id: "m", kind: "movie")
        movie.year = 2024
        #expect(Format.cardLine(movie) == "2024")
        #expect(Format.progress(movie) == 0)
    }

    @Test func bornOn() {
        #expect(Format.bornOn("1970-05-03T00:00:00Z", locale: Locale(identifier: "en_US")) == "Born May 3, 1970")
        #expect(Format.bornOn("x") == nil)
        #expect(Format.bornOn(nil) == nil)
    }
}

struct QualityTests {
    @Test func autoStepsDownByTheMeasuredSpeed() {
        #expect(Quality.lower(than: nil, measuredBps: nil)?.id == "1080p")
        #expect(Quality.lower(than: .auto, measuredBps: 30_000_000)?.id == "1080p")
        #expect(Quality.lower(than: .original, measuredBps: nil)?.id == "1080p")
        #expect(Quality.lower(than: nil, measuredBps: 4_000_000)?.id == "720p-low")
        #expect(Quality.lower(than: Quality.named("1080p"), measuredBps: 20_000_000)?.id == "720p")
        #expect(Quality.lower(than: nil, measuredBps: 500_000)?.id == "480p")
        #expect(Quality.lower(than: Quality.named("480p"), measuredBps: nil) == nil)
    }

    @Test func idsAreTheServersAndOldOnesMapAcross() {
        #expect(Quality.levels.map(\.id) == ["original", "1080p", "720p", "720p-low", "480p"])
        #expect(Quality.named("1080p8").id == "1080p")
        #expect(Quality.named("720p4").id == "720p")
        #expect(Quality.named("720p2").id == "720p-low")
        #expect(Quality.named("480p1").id == "480p")
        #expect(Quality.named("720p").maxWidth == 1280)
        #expect(Quality.named("720p-low").label == "720p · 2 Mbit/s")
        #expect(Quality.named("nonsense") == .auto)
        #expect(Quality.named(nil) == .auto)
    }

    @Test func levelsTheServerNames() {
        #expect(Quality.level("") == .original)
        #expect(Quality.level("720p-low")?.label == "720p · 2 Mbit/s")
        #expect(Quality.level("auto") == nil)
        #expect(Quality.level(nil) == nil)
    }

    @Test func levelsAboveTheCeilingAreNotOffered() {
        #expect(Quality.offered(ceiling: "") == Quality.all)
        #expect(Quality.offered(ceiling: "original") == Quality.all)
        #expect(Quality.offered(ceiling: "720p").map(\.id) == ["auto", "720p", "720p-low", "480p"])
        #expect(Quality.offered(ceiling: "480p").map(\.id) == ["auto", "480p"])
        #expect(Quality.offered(ceiling: "8k") == Quality.all)
        var p = Prefs()
        p.maxQualityHome = "1080p"; p.maxQualityAway = "480p"
        p.homeNetwork = true
        #expect(p.qualityCeiling == "1080p")
        p.homeNetwork = false
        #expect(p.qualityCeiling == "480p")
    }

    @Test func requestSendsTheLevelOrNothing() throws {
        let auto = String(data: try JSONEncoder().encode(PlaybackRequest(quality: .auto)), encoding: .utf8)!
        #expect(!auto.contains("quality") && !auto.contains("maxBitrate") && !auto.contains("maxWidth"))
        let none = String(data: try JSONEncoder().encode(PlaybackRequest()), encoding: .utf8)!
        #expect(!none.contains("quality"))
        let capped = String(data: try JSONEncoder().encode(PlaybackRequest(quality: .named("720p2"))), encoding: .utf8)!
        #expect(capped.contains(#""quality":"720p-low""#) && !capped.contains("maxBitrate") && !capped.contains("maxWidth"))
        let original = String(data: try JSONEncoder().encode(PlaybackRequest(quality: .original)), encoding: .utf8)!
        #expect(original.contains(#""quality":"original""#))
    }

    @Test func startSaysTheLevel() throws {
        let s = try JSONDecoder().decode(PlaybackStart.self, from: Data(#"{"url":"/x","quality":"720p"}"#.utf8))
        #expect(s.quality == "720p" && Quality.level(s.quality)?.label == "720p · 4 Mbit/s")
        #expect(try JSONDecoder().decode(PlaybackStart.self, from: Data(#"{"url":"/x"}"#.utf8)).quality == nil)
    }

    /// Feeds the watch (waiting, time) checks; "s" marks a start or seek, "r" a reset. Returns
    /// the times at which it said to lower the quality.
    func lowersAt(_ steps: [(String, Double)]) -> [Double] {
        var w = StallWatch()
        var out: [Double] = []
        for (what, t) in steps {
            switch what {
            case "s": w.started(at: t)
            case "r": w.reset(at: t)
            default: if w.update(waiting: what == "wait", at: t) { out.append(t) }
            }
        }
        return out
    }

    @Test func stallsAfterTheStartCount() {
        // Waiting while starting doesn't count; the second stall within a minute does.
        #expect(lowersAt([("s", 0), ("wait", 1), ("play", 6), ("wait", 10), ("play", 11), ("wait", 40)]) == [40])
    }

    @Test func oneLongStallCounts() {
        #expect(lowersAt([("s", 0), ("wait", 10), ("wait", 15), ("wait", 16)]) == [16])
    }

    @Test func stallsFarApartAndSeeksDont() {
        #expect(lowersAt([
            ("s", 0), ("wait", 10), ("play", 11),
            ("wait", 80), ("play", 81),            // the first is over a minute old
            ("s", 100), ("wait", 102), ("play", 104), // a seek
            ("r", 120), ("wait", 130),
        ]) == [])
    }
}

struct TrickplayTests {
    let tp = Trickplay(width: 320, height: 180, intervalMs: 10_000, cols: 10, rows: 10, count: 250, url: "/api/v1/versions/v/trickplay/320/{n}.jpg")

    @Test func findsTheSheetAndTile() {
        let first = tp.tile(atMs: 0)
        #expect(first?.sheet == "/api/v1/versions/v/trickplay/320/0.jpg" && first?.col == 0 && first?.row == 0)
        let t = tp.tile(atMs: 1_234_000)  // picture 123: sheet 1, picture 23 there
        #expect(t?.sheet == "/api/v1/versions/v/trickplay/320/1.jpg" && t?.col == 3 && t?.row == 2)
        let last = tp.tile(atMs: 99_000_000)  // past the end: the last picture
        #expect(last?.sheet.hasSuffix("/2.jpg") == true && last?.col == 9 && last?.row == 4)
    }

    @Test func decodesFromThePlaybackAnswer() throws {
        let json = #"{"playId":"p","url":"/x","trickplay":{"width":320,"height":136,"intervalMs":10000,"cols":10,"rows":10,"count":4,"url":"/t/{n}.jpg"}}"#
        let s = try JSONDecoder().decode(PlaybackStart.self, from: Data(json.utf8))
        #expect(s.trickplay?.height == 136 && s.trickplay?.count == 4)
    }
}

struct PrefsTests {
    @Test func missingFieldsTakeTheDefaults() throws {
        let p = try JSONDecoder().decode(Prefs.self, from: Data("{}".utf8))
        #expect(!p.hideSpoilers && !p.showMissingEpisodes && !p.homeNetwork)
        #expect(p.stillWatchingAfter == 3)
        #expect(p.skipBackSeconds == 10 && p.skipForwardSeconds == 10)
        #expect(p.defaultQualityHome == "" && p.maxQualityAway == "")
        #expect(p.qualityCeiling == "")
    }

    @Test func readsAndClampsTheNewFields() throws {
        let json = #"{"hideSpoilers":true,"showMissingEpisodes":true,"stillWatchingAfter":0,"skipBackSeconds":2,"skipForwardSeconds":30,"defaultQualityHome":"1080p","maxQualityHome":"720p","homeNetwork":true}"#
        let p = try JSONDecoder().decode(Prefs.self, from: Data(json.utf8))
        #expect(p.hideSpoilers && p.showMissingEpisodes && p.homeNetwork)
        #expect(p.stillWatchingAfter == 0)
        #expect(p.skipBackSeconds == 5 && p.skipForwardSeconds == 30)
        #expect(p.defaultQualityHome == "1080p" && p.qualityCeiling == "720p")
    }
}

struct UpNextTests {
    @Test func asksAfterEnoughEpisodesInARow() {
        // Default 3: the first two play on by themselves, the third asks.
        #expect(!UpNext.asks(inARow: 0, after: 3))
        #expect(!UpNext.asks(inARow: 1, after: 3))
        #expect(UpNext.asks(inARow: 2, after: 3))
        #expect(UpNext.asks(inARow: 5, after: 3))
        // 1 asks every time; 0 never does.
        #expect(UpNext.asks(inARow: 0, after: 1))
        #expect(!UpNext.asks(inARow: 50, after: 0))
    }

    @Test func offersTheShowsNextUpUnlessItIsThisOne() {
        var show = ItemDetail(id: "s", kind: "show")
        #expect(UpNext.next(after: "e1", show: show) == nil)
        show.nextUp = Card(id: "e1", kind: "episode")
        #expect(UpNext.next(after: "e1", show: show) == nil)
        show.nextUp = Card(id: "e2", kind: "episode")
        #expect(UpNext.next(after: "e1", show: show)?.id == "e2")
        #expect(UpNext.next(after: "e1", show: nil) == nil)
    }

    @Test func creditsToTheEndFinish() {
        let dur: Int64 = 1_800_000
        #expect(UpNext.skipsToEnd(Marker(kind: "credits", startMs: 1_700_000, endMs: 1_795_000), durationMs: dur))
        #expect(!UpNext.skipsToEnd(Marker(kind: "credits", startMs: 1_500_000, endMs: 1_600_000), durationMs: dur))
        #expect(!UpNext.skipsToEnd(Marker(kind: "intro", startMs: 0, endMs: 1_799_000), durationMs: dur))
        #expect(!UpNext.skipsToEnd(Marker(kind: "credits", startMs: 0, endMs: 10), durationMs: 0))
    }
}

struct EventStreamTests {
    func events(_ text: String) -> [ServerEvent] {
        var lines = LineSplitter()
        var parser = EventStreamParser()
        var out: [ServerEvent] = []
        for b in Array(text.utf8) {
            if let line = lines.feed(b), let e = parser.feed(line) { out.append(e) }
        }
        return out
    }

    @Test func readsEventsCommentsAndBlankLines() {
        let stream = "retry: 3000\n\nevent: hello\ndata: {\"user\":\"u1\"}\n\n: ping\n\r\nevent: announcement\r\ndata: {\"id\":\"n1\",\"title\":\"Maintenance\",\"body\":\"Tonight at 10\"}\r\n\r\ndata: a\ndata:b\n\nevent: cut"
        let got = events(stream)
        #expect(got == [
            ServerEvent(type: "hello", data: #"{"user":"u1"}"#),
            ServerEvent(type: "announcement", data: #"{"id":"n1","title":"Maintenance","body":"Tonight at 10"}"#),
            ServerEvent(type: "message", data: "a\nb"),
        ])
        #expect(Announcement.from(got[1]) == Announcement(id: "n1", title: "Maintenance", body: "Tonight at 10"))
        #expect(Announcement.from(got[0]) == nil)
    }

    @Test func announcementWithoutABody() {
        let e = ServerEvent(type: "announcement", data: #"{"id":"n2","title":"Hi"}"#)
        #expect(Announcement.from(e)?.body == "")
        #expect(Announcement.from(ServerEvent(type: "announcement", data: "not json")) == nil)
    }
}
