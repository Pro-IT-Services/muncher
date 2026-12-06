import Foundation

/// What happens at the end of an episode when the show has a next one: count down and play it,
/// or, after enough episodes in a row with nobody pressing anything, ask "Are you still
/// watching?" first. The same rule as the web player.
public enum UpNext {
    /// Seconds the countdown runs before the next episode plays by itself.
    public static let countdown = 10

    /// Whether to ask instead of counting down. `inARow` counts the episodes that started by
    /// themselves since the last input; `after` is the person's `stillWatchingAfter` (0 never asks).
    public static func asks(inARow: Int, after: Int) -> Bool {
        after > 0 && inARow + 1 >= after
    }

    /// The next episode to offer after `itemId`, from its show's page: its `nextUp`, unless that
    /// is the same episode.
    public static func next(after itemId: String, show: ItemDetail?) -> Card? {
        guard let up = show?.nextUp, up.id != itemId else { return nil }
        return up
    }

    /// Skipping credits that run to within this much of the end finishes the episode.
    public static let creditsToEndMs: Int64 = 10_000

    /// Whether skipping `marker` means the title is over (credits that run to the end).
    public static func skipsToEnd(_ marker: Marker, durationMs: Int64) -> Bool {
        marker.kind == "credits" && durationMs > 0 && marker.endMs >= durationMs - creditsToEndMs
    }
}
