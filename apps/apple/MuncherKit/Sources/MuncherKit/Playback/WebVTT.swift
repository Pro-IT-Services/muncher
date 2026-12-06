import Foundation

/// One subtitle: shown from `start` to `end` (seconds), lines of plain text.
public struct Cue: Sendable, Equatable {
    public var start: Double
    public var end: Double
    public var text: String
    public init(start: Double, end: Double, text: String) {
        self.start = start; self.end = end; self.text = text
    }
}

/// The WebVTT the server makes from a file's subtitles, read into cues the player draws in the
/// person's subtitle look. Styling tags (<i>, <b>, <c.x>, <00:01.000>) are dropped; positions and
/// regions are ignored, since the person's look decides where subtitles go.
public enum WebVTT {
    public static func parse(_ text: String) -> [Cue] {
        var cues: [Cue] = []
        let normalized = text.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n")
        for block in normalized.components(separatedBy: "\n\n") {
            var lines = block.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
            while let first = lines.first, first.trimmingCharacters(in: .whitespaces).isEmpty { lines.removeFirst() }
            guard let timeIndex = lines.firstIndex(where: { $0.contains("-->") }) else { continue }
            let head = lines[0]
            if head.hasPrefix("NOTE") || head.hasPrefix("STYLE") || head.hasPrefix("REGION") { continue }
            let times = lines[timeIndex].components(separatedBy: "-->")
            guard times.count == 2,
                  let start = seconds(times[0].trimmingCharacters(in: .whitespaces)),
                  let end = seconds(times[1].trimmingCharacters(in: .whitespaces).split(separator: " ").first.map(String.init) ?? "")
            else { continue }
            let body = lines[(timeIndex + 1)...].map(stripTags).joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
            if !body.isEmpty { cues.append(Cue(start: start, end: end, text: decodeEntities(body))) }
        }
        return cues.sorted { $0.start < $1.start }
    }

    /// "01:02:03.456" or "02:03.456" in seconds.
    static func seconds(_ s: String) -> Double? {
        let parts = s.split(separator: ":").map { $0.replacingOccurrences(of: ",", with: ".") }
        guard parts.count == 2 || parts.count == 3 else { return nil }
        var total = 0.0
        for p in parts {
            guard let v = Double(p) else { return nil }
            total = total * 60 + v
        }
        return total
    }

    private static func stripTags(_ line: String) -> String {
        var out = ""
        var inTag = false
        for ch in line {
            if ch == "<" { inTag = true; continue }
            if ch == ">" && inTag { inTag = false; continue }
            if !inTag { out.append(ch) }
        }
        return out
    }

    private static func decodeEntities(_ s: String) -> String {
        s.replacingOccurrences(of: "&lt;", with: "<").replacingOccurrences(of: "&gt;", with: ">")
            .replacingOccurrences(of: "&nbsp;", with: "\u{00A0}").replacingOccurrences(of: "&amp;", with: "&")
    }

    /// The cues showing at `time`, in order (cues can overlap).
    public static func active(_ cues: [Cue], at time: Double) -> [Cue] {
        cues.filter { $0.start <= time && time < $0.end }
    }
}
