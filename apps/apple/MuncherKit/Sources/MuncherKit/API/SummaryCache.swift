import Foundation
import Observation

/// Titles' header details (logo, tagline, story, genres, scores), fetched in batches: a screen
/// asks for every title it shows at once (Home's rows, a season's episodes) and gets them in one
/// call per `MuncherClient.maxSummaries`, so moving focus shows them without waiting.
///
/// `fetch` is `MuncherClient.summaries`; it is a parameter so tests can count the calls.
@MainActor @Observable
public final class SummaryCache {
    private let fetch: @Sendable ([String]) async throws -> [ItemDetail]
    private var known: [String: ItemDetail] = [:]
    /// Asked for (loading or loaded); a title the server left out stays here, so it isn't asked again.
    @ObservationIgnored private var asked: Set<String> = []

    public init(fetch: @escaping @Sendable ([String]) async throws -> [ItemDetail]) {
        self.fetch = fetch
    }

    public subscript(id: String?) -> ItemDetail? {
        guard let id else { return nil }
        return known[id]
    }

    /// Loads the titles not yet known, in as few calls as possible. A failed batch is asked again next time.
    public func load(_ ids: some Sequence<String?>) async {
        var want: [String] = []
        for case let id? in ids where !id.isEmpty && asked.insert(id).inserted { want.append(id) }
        var start = 0
        while start < want.count {
            let chunk = Array(want[start..<min(want.count, start + MuncherClient.maxSummaries)])
            start += chunk.count
            do {
                for d in try await fetch(chunk) { known[d.id] = d }
            } catch {
                asked.subtract(chunk)
                if error is CancellationError { return }
            }
        }
    }

    /// Forget everything, for example after signing out.
    public func clear() {
        known = [:]
        asked = []
    }
}
