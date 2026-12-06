import Foundation
import Testing
@testable import MuncherKit

@MainActor
struct CacheTests {
    final class Calls: @unchecked Sendable {
        let lock = NSLock()
        var batches: [[String]] = []
        var fail = false
    }

    func cache(_ calls: Calls) -> SummaryCache {
        SummaryCache { ids in
            let fail = calls.lock.withLock { calls.batches.append(ids); return calls.fail }
            if fail { throw APIError(status: 0, code: "unreachable", message: "") }
            // The server leaves out titles it doesn't know ("gone").
            return ids.filter { $0 != "gone" }.map { ItemDetail(id: $0, kind: "movie") }
        }
    }

    @Test func batchesOfAHundredAndAsksOnce() async {
        let calls = Calls()
        let c = cache(calls)
        let ids = (0..<250).map { "i\($0)" } + ["gone", nil, ""]
        await c.load(ids)
        #expect(calls.batches.map(\.count) == [100, 100, 51])
        #expect(c["i0"]?.id == "i0")
        #expect(c["gone"] == nil)
        await c.load(["i1", "gone", "new"])
        #expect(calls.batches.last == ["new"])
    }

    @Test func aFailedBatchIsAskedAgain() async {
        let calls = Calls()
        let c = cache(calls)
        calls.fail = true
        await c.load(["a", "b"])
        #expect(c["a"] == nil)
        calls.fail = false
        await c.load(["a", "b"])
        #expect(c["a"] != nil && calls.batches.count == 2)
        c.clear()
        #expect(c["a"] == nil)
    }
}
