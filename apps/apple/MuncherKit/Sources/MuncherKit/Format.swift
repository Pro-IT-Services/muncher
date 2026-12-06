import Foundation

/// Short texts shown under cards and in the player, the same wording as the web app and the
/// other apps (core/.../Format.kt, apps/tizen/src/format.ts).
public enum Format {
    /// "1 h 09 min", "23 min", "45 s".
    public static func duration(_ ms: Int64) -> String {
        let totalMin = ms / 60_000
        if ms < 60_000 { return "\(ms / 1000) s" }
        if totalMin < 60 { return "\(totalMin) min" }
        return "\(totalMin / 60) h " + String(format: "%02d", Int(totalMin % 60)) + " min"
    }

    /// "1:02:13" or "4:05" for a position in the player.
    public static func clock(_ ms: Int64) -> String {
        let s = max(0, ms / 1000)
        let h = s / 3600, m = (s % 3600) / 60, sec = s % 60
        return h > 0 ? String(format: "%d:%02d:%02d", Int(h), Int(m), Int(sec)) : String(format: "%d:%02d", Int(m), Int(sec))
    }

    /// "S2 E4", or nil for anything that is not an episode.
    public static func episodeCode(_ card: Card) -> String? {
        guard card.kind == "episode" else { return nil }
        guard let s = card.parentIndexNumber else { return card.indexNumber.map { "E\($0)" } }
        guard let e = card.indexNumber else { return "S\(s)" }
        return "S\(s) E\(e)"
    }

    /// What is left to watch, or nil when the card was not started.
    public static func timeLeft(_ card: Card) -> String? {
        guard let runtime = card.runtimeMs, card.positionMs > 0, runtime > 0 else { return nil }
        return "\(duration(max(0, runtime - card.positionMs))) left"
    }

    /// The line under a card: "S2 E4, 23 min left", "1 h 09 min left", "2024".
    public static func cardLine(_ card: Card) -> String {
        let parts = [episodeCode(card), timeLeft(card)].compactMap { $0 }
        if !parts.isEmpty { return parts.joined(separator: ", ") }
        return card.year.map(String.init) ?? ""
    }

    /// How far through, 0 to 1.
    public static func progress(_ card: Card) -> Double {
        guard let runtime = card.runtimeMs, runtime > 0 else { return 0 }
        return min(1, max(0, Double(card.positionMs) / Double(runtime)))
    }

    /// "Born 3 May 1970" in the device's language, from a date (any time part is ignored).
    public static func bornOn(_ birthday: String?, locale: Locale = .current) -> String? {
        guard let b = birthday, b.count >= 10 else { return nil }
        let parts = b.prefix(10).split(separator: "-").compactMap { Int($0) }
        guard parts.count == 3 else { return nil }
        var utc = Calendar(identifier: .gregorian)
        utc.timeZone = TimeZone(identifier: "UTC")!
        guard let date = utc.date(from: DateComponents(year: parts[0], month: parts[1], day: parts[2])) else { return nil }
        let f = DateFormatter()
        f.locale = locale
        f.timeZone = utc.timeZone
        f.dateStyle = .long
        f.timeStyle = .none
        return "Born " + f.string(from: date)
    }
}
