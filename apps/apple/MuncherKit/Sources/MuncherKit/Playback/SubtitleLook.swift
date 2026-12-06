import Foundation

/// A person's subtitle look (Account → Subtitles on the web, or the server's) turned into what
/// the player's subtitle view draws. Sizes are fractions of the video's height.
public struct SubtitleLook: Sendable, Equatable {
    /// RGB, 0 to 1.
    public var textColor: (red: Double, green: Double, blue: Double)
    /// Opacity of the dark box behind the text, 0 for none.
    public var backgroundOpacity: Double
    /// Text height as a fraction of the video height.
    public var textSizeFraction: Double
    /// Gap under the lowest line as a fraction of the video height.
    public var bottomFraction: Double
    public var outline: Bool
    /// sans, serif or mono
    public var font: String

    /// The web player's normal size: 5 % of the picture's height at 100 %.
    public static let normalSize = 0.05

    public init(_ style: SubtitleStyle) {
        textColor = switch style.color {
        case "yellow": (1, 0xE1 / 255.0, 0x4D / 255.0)
        case "cyan": (0x5E / 255.0, 0xE7 / 255.0, 1)
        case "green": (0x7D / 255.0, 1, 0x8A / 255.0)
        default: (1, 1, 1)
        }
        backgroundOpacity = Double(min(100, max(0, style.background))) / 100
        textSizeFraction = Self.normalSize * Double(min(200, max(50, style.size))) / 100
        bottomFraction = Double(min(40, max(0, style.position))) / 100
        outline = style.outline
        font = ["sans", "serif", "mono"].contains(style.font) ? style.font : "sans"
    }

    public static func == (a: SubtitleLook, b: SubtitleLook) -> Bool {
        a.textColor == b.textColor && a.backgroundOpacity == b.backgroundOpacity && a.textSizeFraction == b.textSizeFraction
            && a.bottomFraction == b.bottomFraction && a.outline == b.outline && a.font == b.font
    }
}
