import SwiftUI

/// Muncher's colours (the design canvas's foundations board, the same as the other apps) and
/// the sizes that differ between a TV across the room and a phone in the hand.
enum Theme {
    static let ground = Color(hex: 0x0F0D0A)
    static let surface = Color(hex: 0x1A1712)
    static let raised = Color(hex: 0x241F18)
    static let line = Color(hex: 0x352E24)
    static let paper = Color(hex: 0xF3EDE2)
    static let paperSoft = Color(hex: 0xD8CEBE)
    static let quiet = Color(hex: 0xA89C8A)
    static let amber = Color(hex: 0xF5B83D)
    static let ink = Color(hex: 0x17120A)
    static let ok = Color(hex: 0x6FCF8F)
    static let error = Color(hex: 0xFF7A6B)

    #if os(tvOS)
    static let posterWidth: CGFloat = 220
    static let wideWidth: CGFloat = 400
    static let faceSize: CGFloat = 150
    static let gap: CGFloat = 40
    /// The TV's safe area already keeps 80 points from the screen's edges.
    static let edge: CGFloat = 0
    static let rowSpacing: CGFloat = 50
    #else
    static let posterWidth: CGFloat = 118
    static let wideWidth: CGFloat = 250
    static let faceSize: CGFloat = 84
    static let gap: CGFloat = 12
    static let edge: CGFloat = 16
    static let rowSpacing: CGFloat = 24
    #endif

    static var isTV: Bool {
        #if os(tvOS)
        true
        #else
        false
        #endif
    }
}

extension Color {
    init(hex: UInt32, opacity: Double = 1) {
        self.init(.sRGB, red: Double((hex >> 16) & 0xFF) / 255, green: Double((hex >> 8) & 0xFF) / 255, blue: Double(hex & 0xFF) / 255, opacity: opacity)
    }
}
