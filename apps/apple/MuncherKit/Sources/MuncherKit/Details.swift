import Foundation

/// What a movie's or show's page says about it, worked out the same way in every app
/// (core/.../Details.kt, apps/tizen/src/details.ts).
public enum Details {
    /// Genres in the viewer's language when the server has them.
    public static func genres(_ item: ItemDetail, max: Int = 3) -> [String] {
        item.genres.prefix(max).map { item.genreNames[$0] ?? $0 }
    }

    /// When playback would end if started now: "ends at 22:14" from the time left (or the whole
    /// runtime). Nil without a runtime.
    public static func endsAt(_ item: ItemDetail, now: Date = Date(), timeZone: TimeZone = .current) -> String? {
        guard let runtime = item.runtimeMs, runtime > 0 else { return nil }
        let left = max(0, runtime - (item.userData?.positionMs ?? 0))
        let f = DateFormatter()
        f.dateFormat = "H:mm"
        f.timeZone = timeZone
        return "ends at " + f.string(from: now.addingTimeInterval(Double(left) / 1000))
    }

    /// The line under the title: year, genres, runtime, age rating.
    public static func meta(_ item: ItemDetail) -> [String] {
        [
            item.year.map(String.init),
            genres(item).joined(separator: ", ").nilIfEmpty,
            item.runtimeMs.flatMap { $0 > 0 ? Format.duration($0) : nil },
            item.contentRating.nilIfEmpty,
        ].compactMap { $0 }
    }

    /// A score from another site: "IMDb" and "7.9".
    public struct Score: Sendable, Hashable {
        public var source: String
        public var value: String
    }

    /// Scores from other sites, best known first: IMDb 7.9, Rotten Tomatoes 91%, else TMDb 8.0.
    public static func scores(_ item: ItemDetail) -> [Score] {
        func one(_ v: Double) -> String { String(format: "%.1f", locale: Locale(identifier: "en_US_POSIX"), v) }
        var out: [Score] = []
        let imdb = item.ratings.first { $0.source == "imdb" }
        if let imdb { out.append(Score(source: "IMDb", value: one(imdb.value))) }
        if let rt = item.ratings.first(where: { $0.source == "rotten_tomatoes" }) { out.append(Score(source: "Rotten Tomatoes", value: "\(Int(rt.value))%")) }
        if let mc = item.ratings.first(where: { $0.source == "metacritic" }) { out.append(Score(source: "Metacritic", value: "\(Int(mc.value))")) }
        if imdb == nil, let c = item.communityRating, c > 0 { out.append(Score(source: "TMDb", value: one(c))) }
        return out
    }

    /// One line of the people behind it: "Directed by" and the names.
    public struct CreditLine: Sendable, Hashable {
        public var label: String
        public var names: String
    }

    /// Directed by, Written by (Created by for shows), and the network (shows) or studio.
    public static func credits(_ item: ItemDetail) -> [CreditLine] {
        func names(_ roles: String...) -> [String] {
            var seen = Set<String>()
            return item.crew.filter { c in roles.contains { c.role.caseInsensitiveCompare($0) == .orderedSame } }
                .map(\.name).filter { seen.insert($0).inserted }.prefix(3).map { $0 }
        }
        var out: [CreditLine] = []
        let directors = names("director")
        if !directors.isEmpty { out.append(CreditLine(label: "Directed by", names: directors.joined(separator: ", "))) }
        let writers = names("writer", "screenplay", "creator")
        if !writers.isEmpty { out.append(CreditLine(label: item.kind == "show" ? "Created by" : "Written by", names: writers.joined(separator: ", "))) }
        // A show's network first (where it aired), else the studios that made it.
        let nets = item.kind == "show" ? item.networks : []
        let list = nets.isEmpty ? Array(item.studios.prefix(2)) : Array(nets.prefix(2))
        if !list.isEmpty { out.append(CreditLine(label: nets.isEmpty ? "Studio" : "Network", names: list.joined(separator: ", "))) }
        return out
    }

    /// A version's name in the version menu: its label, else "4K Dolby Vision", "1080p".
    public static func versionName(_ v: Version, index: Int) -> String {
        if !v.label.isEmpty { return v.label }
        let parts = [resolution(width: v.width, height: v.height), hdr(v.hdrFormat)].compactMap { $0 }
        return parts.isEmpty ? "Version \(index + 1)" : parts.joined(separator: " ")
    }

    /// "Slovak, stereo · Slovak subtitles": what will play, under the buttons.
    public static func choiceLine(_ streams: [Stream], audioId: String, subtitleId: String) -> String {
        let audios = streams.filter { $0.kind == "audio" }
        let a = audios.first { $0.id == audioId } ?? audios.first { $0.isDefault } ?? audios.first
        let sub = streams.first { $0.id == subtitleId }
        return [a.map(Tracks.label), sub.map { "\(Tracks.label($0)) subtitles" } ?? "No subtitles"].compactMap { $0 }.joined(separator: "  ·  ")
    }

    /// Picture and sound of a version: "4K", "Dolby Vision", "5.1 Dolby Digital Plus", "Subtitles: Slovak, English".
    public static func badges(_ version: Version?) -> [String] {
        guard let version else { return [] }
        let streams = version.streams
        var out: [String] = []
        if let r = resolution(width: version.width, height: version.height) { out.append(r) }
        if let h = hdr(version.hdrFormat) { out.append(h) }
        if let a = streams.filter({ $0.kind == "audio" }).max(by: { $0.channels < $1.channels }) { out.append(audio(a)) }
        var seen = Set<String>()
        let subs = streams.filter { $0.kind == "subtitle" }.map { Tracks.languageName($0.language) }.filter { !$0.isEmpty && seen.insert($0).inserted }
        if !subs.isEmpty {
            out.append("Subtitles: " + subs.prefix(3).joined(separator: ", ") + (subs.count > 3 ? " +\(subs.count - 3)" : ""))
        }
        return out
    }

    public static func resolution(width: Int, height: Int) -> String? {
        if width >= 3200 || height >= 1700 { return "4K" }
        if width >= 1800 || height >= 1000 { return "1080p" }
        if width >= 1200 || height >= 700 { return "720p" }
        return width > 0 ? "SD" : nil
    }

    public static func hdr(_ format: String) -> String? {
        let f = format.lowercased()
        if f.isEmpty { return nil }
        if f.contains("dolby vision") || f.contains("dovi") { return "Dolby Vision" }
        if f.contains("hdr10+") { return "HDR10+" }
        if f.contains("hlg") { return "HLG" }
        return "HDR10"
    }

    public static func audio(_ s: Stream) -> String {
        let ch: String? = switch s.channels {
        case 0: nil
        case 1: "Mono"
        case 2: "Stereo"
        case 6: "5.1"
        case 8: "7.1"
        default: "\(s.channels) ch"
        }
        let p = s.profile.lowercased()
        let atmos = (s.title + " " + s.profile).lowercased().contains("atmos") || p.contains("joc")
        let codec: String = switch s.codec.lowercased() {
        case "eac3": atmos ? "Dolby Atmos" : "Dolby Digital Plus"
        case "ac3": "Dolby Digital"
        case "truehd": atmos ? "Dolby Atmos" : "Dolby TrueHD"
        case "dts": p.contains("hd ma") || p.contains("dts-hd") ? "DTS-HD MA" : "DTS"
        case "flac": "FLAC"
        case "opus": "Opus"
        case "aac": "AAC"
        case "mp3": "MP3"
        default: s.codec.uppercased()
        }
        return [ch, codec].compactMap { $0 }.joined(separator: " ")
    }
}

extension String {
    var nilIfEmpty: String? { isEmpty ? nil : self }
}
