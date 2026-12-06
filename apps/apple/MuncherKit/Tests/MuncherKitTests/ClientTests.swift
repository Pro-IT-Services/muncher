import Foundation
import Testing
@testable import MuncherKit

struct ClientTests {
    @Test func sendsTheTokenAndReadsLibraries() async throws {
        let stub = Stub { _ in (200, #"[{"id":"l1","name":"Movies","kind":"movie","extra":1},{"id":"l2","name":"Music","kind":"music"}]"#) }
        let libs = try await stub.client().libraries()
        #expect(libs.map(\.id) == ["l1", "l2"])
        #expect(libs[0].isVideo && !libs[1].isVideo)
        let seen = try #require(stub.seen.first)
        #expect(seen.url.path == "/api/v1/libraries")
        #expect(seen.headers["Authorization"] == "Bearer tok")
    }

    @Test func errorsCarryTheServersCode() async {
        let stub = Stub { _ in (400, #"{"error":{"code":"bad_query","message":"Too short."}}"#) }
        do {
            _ = try await stub.client().search("a")
            Issue.record("expected an error")
        } catch let e as APIError {
            #expect(e == APIError(status: 400, code: "bad_query", message: "Too short."))
        } catch {
            Issue.record("unexpected \(error)")
        }
    }

    @Test func pendingDeviceSignInIsNil() async throws {
        let stub = Stub { r in
            r.url!.path.hasSuffix("/poll") ? (400, #"{"error":{"code":"authorization_pending","message":"wait"}}"#) : (200, "{}")
        }
        #expect(try await stub.client(token: nil).pollDeviceSignIn("dc") == nil)
        #expect(stub.seen.first?.headers["Authorization"] == nil)
        let body = try #require(stub.seen.first?.body)
        #expect(String(decoding: body, as: UTF8.self) == #"{"deviceCode":"dc"}"#)
    }

    @Test func searchEverywhereAndInOneLibrary() async throws {
        let stub = Stub { _ in (200, #"{"items":[{"id":"m1","kind":"movie","title":"Alien"}],"people":[{"id":"p1","name":"Sigourney Weaver"}]}"#) }
        let c = stub.client()
        let all = try await c.search("alien & co+")
        #expect(all.items.map(\.title) == ["Alien"])
        #expect(all.people.map(\.name) == ["Sigourney Weaver"])
        _ = try await c.search("x", libraryId: "lib 1", limit: 5)
        let urls = stub.seen.map { $0.url.absoluteString }
        #expect(urls[0] == "http://muncher.test/api/v1/search?q=alien%20%26%20co%2B&limit=60")
        #expect(urls[1] == "http://muncher.test/api/v1/search?q=x&limit=5&library=lib%201")
    }

    @Test func itemWithVersionsAndStreams() async throws {
        let json = #"""
        {"id":"i1","kind":"movie","title":"Heat","year":1995,"runtimeMs":10200000,
         "genres":["Crime"],"genreNames":{"Crime":"Krimi"},
         "userData":{"played":false,"positionMs":600000,"favorite":true},
         "versions":[{"id":"v1","width":3840,"height":2160,"hdrFormat":"Dolby Vision",
           "files":[{"id":"f1","container":"mkv","streams":[
             {"id":"s1","kind":"video","codec":"hevc"},
             {"id":"s2","kind":"audio","codec":"eac3","language":"eng","channels":6,"default":true},
             {"id":"s3","kind":"subtitle","codec":"subrip","language":"slo","forced":true}]}]}]}
        """#
        let stub = Stub { _ in (200, json) }
        let item = try await stub.client().item("i1")
        #expect(item.title == "Heat" && item.year == 1995)
        #expect(item.userData?.favorite == true)
        let v = try #require(item.versions.first)
        #expect(v.streams.count == 3)
        #expect(v.streams[1].isDefault)
        #expect(Details.genres(item) == ["Krimi"])
        #expect(Details.badges(v) == ["4K", "Dolby Vision", "5.1 Dolby Digital Plus", "Subtitles: Slovak"])
    }

    @Test func parseServer() {
        #expect(MuncherClient.parseServer("10.0.0.5:8080")?.absoluteString == "http://10.0.0.5:8080/")
        #expect(MuncherClient.parseServer(" https://tv.example.com/web/home?x=1 ")?.absoluteString == "https://tv.example.com/")
        #expect(MuncherClient.parseServer("ftp://x") == nil)
        #expect(MuncherClient.parseServer("") == nil)
    }

    @Test func resolvesStreamsAndImages() {
        let c = MuncherClient(server: URL(string: "http://h:1/")!, token: "t")
        #expect(c.resolve("/api/v1/playback/x/master.m3u8")?.absoluteString == "http://h:1/api/v1/playback/x/master.m3u8")
        #expect(c.imageURL("abc")?.absoluteString == "http://h:1/api/v1/images/abc")
        #expect(c.imageURL("") == nil)
        #expect(c.authorization == "Bearer t")
    }

    @Test func signInSendsTheCodeAndReadsTwoFactorErrors() async throws {
        // The stub sees the body as a stream it has already read, so it answers by turn.
        let turn = Turn()
        let stub = Stub { _ in
            turn.next() == 0 ? (401, #"{"error":{"code":"totp_required","message":"code needed"}}"#) : (401, #"{"error":{"code":"totp_invalid","message":"wrong"}}"#)
        }
        let c = stub.client(token: nil)
        let device = DeviceInfo(id: "d", name: "TV", client: "x", version: "1", platform: "tvos")
        do {
            _ = try await c.signIn(username: "ann", password: "pw", device: device)
            Issue.record("expected an error")
        } catch let e as APIError {
            #expect(e.status == 401 && e.code == "totp_required")
        }
        do {
            _ = try await c.signIn(username: "ann", password: "pw", code: " 123456 ", device: device)
            Issue.record("expected an error")
        } catch let e as APIError {
            #expect(e.code == "totp_invalid")
        }
        let first = String(decoding: try #require(stub.seen.first?.body), as: UTF8.self)
        #expect(!first.contains("code"))
        let second = String(decoding: try #require(stub.seen.last?.body), as: UTF8.self)
        #expect(second.contains(#""code":"123456""#))
    }

    @Test func signInAnswerThatNeedsTwoFactor() throws {
        let top = try JSONDecoder().decode(SignedIn.self, from: Data(#"{"token":"t","mustSetUpTwoFactor":true}"#.utf8))
        #expect(top.mustSetUpTwoFactor)
        let inUser = try JSONDecoder().decode(SignedIn.self, from: Data(#"{"token":"t","user":{"id":"u","username":"a","mustSetUpTwoFactor":true}}"#.utf8))
        #expect(inUser.mustSetUpTwoFactor && inUser.user?.mustSetUpTwoFactor == true)
        let plain = try JSONDecoder().decode(SignedIn.self, from: Data(#"{"token":"t","user":{"id":"u","username":"a"}}"#.utf8))
        #expect(!plain.mustSetUpTwoFactor)
    }

    @Test func watchingCalls() async throws {
        let stub = Stub { r in
            switch r.url!.path {
            case "/api/v1/items/m1/rating": (200, #"{"rating":-1}"#)
            case "/api/v1/items/m1/watchlist": (200, #"{"watchlist":true}"#)
            default: (200, #"{"hidden":true,"itemId":"s1"}"#)
            }
        }
        let c = stub.client()
        try await c.setContinueHidden("s1", true)
        #expect(try await c.setRating("m1", -1) == -1)
        #expect(try await c.setWatchlist("m1", true))
        let seen = stub.seen
        #expect(seen.map(\.method) == ["PUT", "PUT", "PUT"])
        #expect(seen[0].url.path == "/api/v1/items/s1/continue-hidden")
        #expect(String(decoding: seen[0].body ?? Data(), as: UTF8.self) == #"{"hidden":true}"#)
        #expect(String(decoding: seen[1].body ?? Data(), as: UTF8.self) == #"{"rating":-1}"#)
        #expect(String(decoding: seen[2].body ?? Data(), as: UTF8.self) == #"{"watchlist":true}"#)
    }

    @Test func watchlistAndMissingEpisodes() async throws {
        let stub = Stub { r in
            r.url!.path == "/api/v1/watchlist"
                ? (200, #"{"items":[{"id":"w1","kind":"movie","title":"Heat","itemId":"m1","card":{"id":"m1","kind":"movie","title":"Heat"},"addedAt":"2026-01-01T00:00:00Z"},{"id":"w2","kind":"show","title":"Later","tmdbId":5,"year":2027,"posterUrl":"https://image.tmdb.org/t/p/w342/x.jpg","addedAt":"2026-01-01T00:00:00Z"}]}"#)
                : (200, #"{"enabled":true,"seasons":[{"season":2,"episodes":[{"number":3,"title":"Gone","airDate":"2024-02-01"},{"number":4}]}]}"#)
        }
        let c = stub.client()
        let list = try await c.watchlist()
        #expect(list.map(\.id) == ["w1", "w2"])
        #expect(list[0].card?.id == "m1" && list[1].card == nil)
        #expect(list[1].posterUrl == "https://image.tmdb.org/t/p/w342/x.jpg" && list[1].year == 2027)
        let missing = try await c.missingEpisodes("s1")
        #expect(missing.enabled && !missing.unavailable)
        #expect(missing.seasons.first?.episodes == [.init(number: 3, title: "Gone", airDate: "2024-02-01"), .init(number: 4)])
        #expect(stub.seen.last?.url.path == "/api/v1/items/s1/missing-episodes")
    }

    @Test func cardsAndUserDataCarryTheNewFields() throws {
        let card = try JSONDecoder().decode(Card.self, from: Data(#"{"id":"e","kind":"episode","title":"Episode 3","nextUp":true,"spoiler":true}"#.utf8))
        #expect(card.nextUp && card.spoiler && card.backdropId == nil)
        let plain = try JSONDecoder().decode(Card.self, from: Data(#"{"id":"m","kind":"movie"}"#.utf8))
        #expect(!plain.nextUp && !plain.spoiler)
        let item = try JSONDecoder().decode(ItemDetail.self, from: Data(#"{"id":"e","kind":"episode","show":{"id":"s1","title":"Lost","year":2004},"userData":{"rating":1,"watchlist":true,"hiddenFromContinue":true}}"#.utf8))
        #expect(item.show == ShowRef(id: "s1", title: "Lost"))
        #expect(item.userData?.rating == 1 && item.userData?.watchlist == true && item.userData?.hiddenFromContinue == true)
        let none = try JSONDecoder().decode(UserData.self, from: Data("{}".utf8))
        #expect(none.rating == 0 && !none.watchlist && !none.hiddenFromContinue)
    }

    @Test func eventsRequestCarriesTheToken() {
        let r = MuncherClient(server: URL(string: "http://h:1/")!, token: "t").eventsRequest()
        #expect(r?.url?.absoluteString == "http://h:1/api/v1/events")
        #expect(r?.value(forHTTPHeaderField: "Authorization") == "Bearer t")
        #expect(r?.value(forHTTPHeaderField: "Accept") == "text/event-stream")
    }
}

/// Counts calls, for stubs that answer differently by turn.
final class Turn: @unchecked Sendable {
    private let lock = NSLock()
    private var n = 0
    func next() -> Int { lock.withLock { defer { n += 1 }; return n } }
}
