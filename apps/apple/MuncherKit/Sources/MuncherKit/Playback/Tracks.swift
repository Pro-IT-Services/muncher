import Foundation

/// The audio and subtitle tracks to start with; empty strings leave the choice to the file.
public struct TrackChoice: Sendable, Equatable {
    public var audioId: String
    public var subtitleId: String
    public init(audioId: String, subtitleId: String) {
        self.audioId = audioId; self.subtitleId = subtitleId
    }
}

public enum Tracks {
    private static func sameLanguage(_ a: String?, _ b: String?) -> Bool {
        guard let a, let b, !a.isEmpty, !b.isEmpty else { return false }
        return a == b || a.prefix(2) == b.prefix(2)
    }

    /// The same rule as the web player and the other apps: audio in the preferred language (else
    /// the file's default); subtitles off, forced only, or always, preferring the subtitle language.
    public static func defaults(_ streams: [Stream], prefs: Prefs?) -> TrackChoice {
        let audios = streams.filter { $0.kind == "audio" }
        let subs = streams.filter { $0.kind == "subtitle" }
        var audio = ""
        if let lang = prefs?.audioLanguage, !lang.isEmpty {
            audio = audios.first { sameLanguage($0.language, lang) }?.id ?? ""
        }
        let mode = (prefs?.subtitleMode).flatMap { $0.isEmpty ? nil : $0 } ?? "forced"
        var subtitle = ""
        if mode == "always" {
            let pick = subs.filter { !$0.forced }
            if let lang = prefs?.subtitleLanguage, !lang.isEmpty {
                subtitle = pick.first { sameLanguage($0.language, lang) }?.id ?? ""
            } else {
                subtitle = pick.first?.id ?? ""
            }
        }
        if subtitle.isEmpty && mode != "off" {
            let forced = subs.filter(\.forced)
            let audioLang = audios.first { $0.id == audio }?.language ?? (audios.first { $0.isDefault } ?? audios.first)?.language
            subtitle = (forced.first { sameLanguage($0.language, audioLang) } ?? forced.first)?.id ?? ""
        }
        return TrackChoice(audioId: audio, subtitleId: subtitle)
    }

    /// "Slovak", "English, forced", "English, commentary": a track's name in menus.
    public static func label(_ s: Stream) -> String {
        let lang = languageName(s.language)
        var title = s.title.trimmingCharacters(in: .whitespaces)
        // Titles often repeat the language ("Slovak (Forced)"); keep only what they add.
        if !lang.isEmpty, title.lowercased().hasPrefix(lang.lowercased()) { title = String(title.dropFirst(lang.count)) }
        title = title.trimmingCharacters(in: CharacterSet(charactersIn: " ()-,"))
        if title.caseInsensitiveCompare("forced") == .orderedSame && s.forced { title = "" }
        var parts = [lang.isEmpty ? (s.kind == "audio" ? "Audio" : "Subtitles") : lang]
        if !title.isEmpty { parts.append(title) }
        if s.forced { parts.append("forced") }
        if s.kind == "audio", let ch = channels(s) { parts.append(ch) }
        return parts.joined(separator: ", ")
    }

    private static func channels(_ s: Stream) -> String? {
        switch s.channels {
        case 0: nil
        case 1: "mono"
        case 2: "stereo"
        case 6: "5.1"
        case 8: "7.1"
        default: "\(s.channels) channels"
        }
    }

    /// An ISO 639 code as an English name, or the code itself when unknown.
    public static func languageName(_ code: String) -> String {
        if code.isEmpty || code == "und" { return "" }
        let c = code.lowercased()
        let wanted = bibliographic[c] ?? c
        let english = Locale(identifier: "en")
        if let name = english.localizedString(forLanguageCode: wanted), name.lowercased() != wanted { return name }
        return code.uppercased()
    }

    /// ISO 639-2/B codes video files often carry instead of the /T ones (slo, cze, ger).
    private static let bibliographic: [String: String] = [
        "alb": "sq", "arm": "hy", "baq": "eu", "bur": "my", "chi": "zh", "cze": "cs",
        "dut": "nl", "fre": "fr", "geo": "ka", "ger": "de", "gre": "el", "ice": "is",
        "mac": "mk", "mao": "mi", "may": "ms", "per": "fa", "rum": "ro", "slo": "sk",
        "tib": "bo", "wel": "cy",
    ]
}
