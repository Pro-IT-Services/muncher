import Foundation

/// How good a picture the person wants. The levels are the server's (the same ids as the admin's
/// ceiling and the person's defaults); a level is sent as `quality` and the server holds the
/// ceiling whatever is sent. Auto sends nothing, so the server starts at the person's default
/// for this connection, and steps down by itself when the stream can't keep up (`StallWatch`).
public struct Quality: Sendable, Hashable, Identifiable {
    /// The server's level id, kept in the device's settings.
    public let id: String
    public let label: String
    /// Bits per second the level allows; 0 for no limit. Auto steps down by it.
    public let maxBitrate: Int64
    /// Pixels; 0 lets the server choose.
    public let maxWidth: Int

    public static let auto = Quality(id: "auto", label: "Auto", maxBitrate: 0, maxWidth: 0)
    public static let original = Quality(id: "original", label: "Original", maxBitrate: 0, maxWidth: 0)
    /// The levels Auto steps down through, best first.
    public static let ladder = [
        Quality(id: "1080p", label: "1080p · 8 Mbit/s", maxBitrate: 9_000_000, maxWidth: 1920),
        Quality(id: "720p", label: "720p · 4 Mbit/s", maxBitrate: 4_500_000, maxWidth: 1280),
        Quality(id: "720p-low", label: "720p · 2 Mbit/s", maxBitrate: 2_200_000, maxWidth: 1280),
        Quality(id: "480p", label: "480p · 1 Mbit/s", maxBitrate: 1_100_000, maxWidth: 854),
    ]
    /// The server's levels, best first.
    public static let levels = [original] + ladder
    /// What the player offers when there is no ceiling, in order.
    public static let all = [auto] + levels

    /// Ids this app saved before the levels took the server's ids.
    static let renamed = ["1080p8": "1080p", "720p4": "720p", "720p2": "720p-low", "480p1": "480p"]

    /// A saved choice (old ids are read as their new ones); Auto for anything unknown.
    public static func named(_ id: String?) -> Quality {
        let id = id.map { renamed[$0] ?? $0 }
        return all.first { $0.id == id } ?? .auto
    }

    /// A level the server named; "" is original. Nil when it isn't one.
    public static func level(_ id: String?) -> Quality? {
        guard let id else { return nil }
        return levels.first { $0.id == (id.isEmpty ? "original" : id) }
    }

    /// What the player offers under a ceiling ("" for none): Auto, then the ceiling and below.
    /// An unknown ceiling limits nothing (the server holds it anyway).
    public static func offered(ceiling: String) -> [Quality] {
        guard let top = level(ceiling), let i = levels.firstIndex(of: top) else { return all }
        return [auto] + levels[i...]
    }

    /// The level below `current` (nil or Original: no limit yet) for a stream that keeps
    /// stalling: the best one that fits in 80% of the measured speed, else the next one down.
    /// Nil when there is nothing lower.
    public static func lower(than current: Quality?, measuredBps: Double?) -> Quality? {
        let below = ladder.filter { current == nil || current!.maxBitrate == 0 || $0.maxBitrate < current!.maxBitrate }
        guard let next = below.first else { return nil }
        guard let m = measuredBps, m > 0 else { return next }
        return below.first { Double($0.maxBitrate) <= m * 0.8 } ?? below.last
    }
}

/// Watches a stream for stalls, for Auto quality: two stalls within a minute, or one that lasts
/// 6 seconds, mean the connection can't keep up. Waiting just after a start or a seek doesn't
/// count. Times are seconds on any steady clock.
public struct StallWatch: Sendable {
    public static let window = 60.0
    public static let long = 6.0
    public static let grace = 5.0

    private var quietUntil = 0.0
    private var stalls: [Double] = []
    private var stallingSince: Double?

    public init() {}

    /// A new stream started, or the person moved in it.
    public mutating func started(at now: Double) {
        quietUntil = now + Self.grace
        stallingSince = nil
    }

    /// The new stream after a quality change: forget the old stalls too.
    public mutating func reset(at now: Double) {
        stalls = []
        started(at: now)
    }

    /// Call on every check with whether the player is waiting for data. True when the quality
    /// should go down.
    public mutating func update(waiting: Bool, at now: Double) -> Bool {
        guard waiting else { stallingSince = nil; return false }
        if now < quietUntil { return false }
        if stallingSince == nil {
            stallingSince = now
            stalls = stalls.filter { now - $0 < Self.window } + [now]
            if stalls.count >= 2 { return true }
        }
        return now - stallingSince! >= Self.long
    }
}
