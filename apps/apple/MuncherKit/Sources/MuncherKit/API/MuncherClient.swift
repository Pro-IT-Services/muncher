import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

/// A failed call: the HTTP status (0 when the server could not be reached) and Muncher's error
/// code, for example `authorization_pending`.
public struct APIError: Error, LocalizedError, Sendable, Equatable {
    public var status: Int
    public var code: String
    public var message: String
    public init(status: Int, code: String, message: String) {
        self.status = status; self.code = code; self.message = message
    }
    public var errorDescription: String? { message }
}

/// Muncher's own API (`/api/v1`). One client per server and signed-in person; `token` is nil
/// before signing in.
public struct MuncherClient: Sendable {
    /// How many titles one `summaries` call may name.
    public static let maxSummaries = 100

    /// The server's origin, such as `http://192.168.1.20:8080/`.
    public let server: URL
    public let token: String?
    private let session: URLSession

    public init(server: URL, token: String? = nil, session: URLSession = .shared) {
        self.server = server
        self.token = token
        self.session = session
    }

    /// Absolute address for a path the server returned, such as a stream or playlist URL.
    public func resolve(_ path: String) -> URL? {
        URL(string: path, relativeTo: server)?.absoluteURL
    }

    public func imageURL(_ id: String?) -> URL? {
        guard let id, !id.isEmpty else { return nil }
        return resolve("/api/v1/images/\(id)")
    }

    /// The Authorization header value for players and image loaders.
    public var authorization: String? { token.map { "Bearer \($0)" } }

    // MARK: sign-in

    public func systemInfo() async throws -> SystemInfo { try await get("/api/v1/system/info") }

    public func startDeviceSignIn(_ device: DeviceInfo) async throws -> DeviceCode {
        try await post("/api/v1/auth/device/start", ["device": device])
    }

    /// Nil while the code is not approved yet; throws when it was declined or ran out.
    public func pollDeviceSignIn(_ deviceCode: String) async throws -> SignedIn? {
        do {
            return try await post("/api/v1/auth/device/poll", ["deviceCode": deviceCode])
        } catch let e as APIError where e.code == "authorization_pending" || e.code == "slow_down" {
            return nil
        }
    }

    /// Signs in with a password, and `code` (an authenticator or recovery code) for an account
    /// with two-factor sign-in. Without the code such an account gets 401 `totp_required`; a
    /// wrong or used one `totp_invalid`.
    public func signIn(username: String, password: String, code: String? = nil, device: DeviceInfo) async throws -> SignedIn {
        try await post("/api/v1/auth/login", LoginBody(username: username, password: password, code: code?.trimmingCharacters(in: .whitespaces).nilIfEmpty, useCookie: false, device: device))
    }

    public func signOut() async throws {
        _ = try await send("POST", "/api/v1/auth/logout", body: nil)
    }

    public func me() async throws -> User { try await get("/api/v1/auth/me") }

    public func prefs() async throws -> Prefs { try await get("/api/v1/me/prefs") }

    // MARK: browsing

    public func libraries() async throws -> [Library] { try await get("/api/v1/libraries") }

    public func home() async throws -> Home { try await get("/api/v1/home") }

    /// A page of a library's titles. Each sort starts with the newest, highest rated or A; with
    /// `reverse` the same list is read from the other end (oldest, lowest, Z first).
    public func libraryItems(_ libraryId: String, sort: String = "added", offset: Int = 0, limit: Int = 100, reverse: Bool = false) async throws -> ItemPage {
        var path = "/api/v1/libraries/\(Self.encode(libraryId))/items?sort=\(Self.encode(sort))&offset=\(offset)&limit=\(limit)"
        if reverse { path += "&reverse=true" }
        return try await get(path)
    }

    /// The header details (logo, tagline, story, genres, scores) of up to `maxSummaries` titles
    /// in one call, in the order asked; titles the server doesn't have or won't show are left out.
    public func summaries(_ ids: [String]) async throws -> [ItemDetail] {
        precondition(ids.count <= Self.maxSummaries, "at most \(Self.maxSummaries) ids")
        if ids.isEmpty { return [] }
        return try await get("/api/v1/items/summaries?ids=" + ids.map(Self.encode).joined(separator: ","))
    }

    /// Titles, episodes and people whose names or stories match `query`, best first. With a
    /// `libraryId`, only that library's own titles (no episodes, no people).
    public func search(_ query: String, libraryId: String? = nil, limit: Int = 60) async throws -> SearchResult {
        var path = "/api/v1/search?q=\(Self.encode(query))&limit=\(limit)"
        if let libraryId { path += "&library=\(Self.encode(libraryId))" }
        return try await get(path)
    }

    public func person(_ id: String) async throws -> Person { try await get("/api/v1/people/\(Self.encode(id))") }

    public func item(_ id: String) async throws -> ItemDetail { try await get("/api/v1/items/\(Self.encode(id))") }

    public func children(_ id: String) async throws -> [Card] { try await get("/api/v1/items/\(Self.encode(id))/children") }

    /// Watched or not; shows and seasons mark every episode.
    public func setPlayed(_ id: String, _ played: Bool) async throws {
        _ = try await send("POST", "/api/v1/items/\(Self.encode(id))/played", body: try Self.encoder.encode(["played": played]))
    }

    /// Adds to or removes from favourites; returns what the server saved.
    public func setFavorite(_ id: String, _ favorite: Bool) async throws -> Bool {
        let data = try await send("POST", "/api/v1/items/\(Self.encode(id))/favorite", body: try Self.encoder.encode(["favorite": favorite]))
        return (try? Self.decoder.decode(UserData.self, from: data))?.favorite ?? favorite
    }

    /// Hides a title from Continue Watching (and Next Up), or shows it again. For an episode,
    /// pass its show. Progress is kept.
    public func setContinueHidden(_ id: String, _ hidden: Bool) async throws {
        _ = try await send("PUT", "/api/v1/items/\(Self.encode(id))/continue-hidden", body: try Self.encoder.encode(["hidden": hidden]))
    }

    /// Thumbs up (1), down (-1) or none (0) for a movie, show or episode; returns what was saved.
    public func setRating(_ id: String, _ rating: Int) async throws -> Int {
        let data = try await send("PUT", "/api/v1/items/\(Self.encode(id))/rating", body: try Self.encoder.encode(["rating": rating]))
        return (try? Self.decoder.decode(RatingBody.self, from: data))?.rating ?? rating
    }

    /// Puts a movie or show on the watchlist or takes it off; returns what was saved.
    public func setWatchlist(_ id: String, _ on: Bool) async throws -> Bool {
        let data = try await send("PUT", "/api/v1/items/\(Self.encode(id))/watchlist", body: try Self.encoder.encode(["watchlist": on]))
        return (try? Self.decoder.decode(WatchlistBody.self, from: data))?.watchlist ?? on
    }

    /// The person's watchlist, newest first.
    public func watchlist() async throws -> [WatchlistEntry] {
        let answer: WatchlistAnswer = try await get("/api/v1/watchlist")
        return answer.items
    }

    /// Aired episodes of a show or season that the library lacks.
    public func missingEpisodes(_ id: String) async throws -> MissingEpisodes {
        try await get("/api/v1/items/\(Self.encode(id))/missing-episodes")
    }

    // MARK: playback

    public func startPlayback(_ itemId: String, _ request: PlaybackRequest) async throws -> PlaybackStart {
        try await post("/api/v1/items/\(Self.encode(itemId))/playback", request)
    }

    @discardableResult
    public func reportProgress(_ itemId: String, positionMs: Int64, durationMs: Int64?) async throws -> UserData {
        try await post("/api/v1/items/\(Self.encode(itemId))/progress", ProgressBody(positionMs: positionMs, durationMs: durationMs))
    }

    public func stopPlayback(playId: String, sessionId: String?, positionMs: Int64) async throws {
        _ = try await send("POST", "/api/v1/playback/stop", body: try Self.encoder.encode(StopBody(playId: playId, sessionId: sessionId, positionMs: positionMs)))
    }

    /// Text the server sends as it is, such as a WebVTT subtitle file.
    public func text(_ path: String) async throws -> String {
        String(decoding: try await send("GET", path, body: nil), as: UTF8.self)
    }

    /// The request for the live event stream (Server-Sent Events), signed in with the header.
    /// Read it with `URLSession.bytes(for:)`, `LineSplitter` and `EventStreamParser`.
    public func eventsRequest() -> URLRequest? {
        guard let url = resolve("/api/v1/events") else { return nil }
        // The server sends a comment every 25 seconds; a minute of silence means it is gone.
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 60)
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        if let authorization { request.setValue(authorization, forHTTPHeaderField: "Authorization") }
        return request
    }

    /// An image's bytes (images need the sign-in, so they are fetched here, not by AsyncImage).
    public func data(_ url: URL) async throws -> Data {
        try await send(url: url, method: "GET", body: nil)
    }

    // MARK: plumbing

    private func get<T: Decodable>(_ path: String) async throws -> T {
        try decode(try await send("GET", path, body: nil))
    }

    private func post<B: Encodable, T: Decodable>(_ path: String, _ body: B) async throws -> T {
        try decode(try await send("POST", path, body: try Self.encoder.encode(body)))
    }

    private func decode<T: Decodable>(_ data: Data) throws -> T {
        do {
            return try Self.decoder.decode(T.self, from: data.isEmpty ? Data("{}".utf8) : data)
        } catch {
            throw APIError(status: 200, code: "bad_answer", message: "The server's answer could not be read.")
        }
    }

    private func send(_ method: String, _ path: String, body: Data?) async throws -> Data {
        guard let url = resolve(path) else { throw APIError(status: 0, code: "bad_address", message: "Bad address: \(path)") }
        return try await send(url: url, method: method, body: body)
    }

    private func send(url: URL, method: String, body: Data?) async throws -> Data {
        var request = URLRequest(url: url, timeoutInterval: 20)
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if let authorization { request.setValue(authorization, forHTTPHeaderField: "Authorization") }
        if method == "POST" || method == "PUT" {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = body ?? Data()
        }
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch is CancellationError {
            throw CancellationError()
        } catch let e as URLError where e.code == .cancelled {
            throw CancellationError()
        } catch {
            throw APIError(status: 0, code: "unreachable", message: "Can't reach the server: \(error.localizedDescription)")
        }
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else {
            let detail = (try? Self.decoder.decode(ErrorBody.self, from: data))?.error
            throw APIError(
                status: status,
                code: detail?.code.isEmpty == false ? detail!.code : "http_\(status)",
                message: detail?.message.isEmpty == false ? detail!.message : "HTTP \(status)"
            )
        }
        return data
    }

    /// A query or path value, with everything but letters, digits and `-._~` escaped.
    static func encode(_ s: String) -> String {
        s.addingPercentEncoding(withAllowedCharacters: unreserved) ?? s
    }

    private static let unreserved = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")
    static let decoder = JSONDecoder()
    static let encoder = JSONEncoder()

    /// Turns what someone typed into a server origin: adds http:// when no scheme is given and
    /// drops any path. Nil when it can't be an address.
    public static func parseServer(_ typed: String) -> URL? {
        let t = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        if t.isEmpty { return nil }
        let withScheme = t.contains("://") ? t : "http://\(t)"
        guard var parts = URLComponents(string: withScheme),
              let scheme = parts.scheme?.lowercased(), scheme == "http" || scheme == "https",
              let host = parts.host, !host.isEmpty
        else { return nil }
        parts.scheme = scheme
        parts.path = "/"
        parts.query = nil
        parts.fragment = nil
        parts.user = nil
        parts.password = nil
        return parts.url
    }
}

private struct LoginBody: Encodable {
    var username: String
    var password: String
    var code: String?
    var useCookie: Bool
    var device: DeviceInfo
}

private struct RatingBody: Decodable {
    var rating: Int
}

private struct WatchlistBody: Decodable {
    var watchlist: Bool
}

private struct ProgressBody: Encodable {
    var positionMs: Int64
    var durationMs: Int64?
}

private struct StopBody: Encodable {
    var playId: String
    var sessionId: String?
    var positionMs: Int64
}

private struct ErrorBody: Decodable {
    struct Detail: Decodable {
        var code = ""
        var message = ""
        init(from d: Decoder) throws {
            let c = try d.container(keyedBy: CodingKeys.self)
            code = try c.get(.code, "")
            message = try c.get(.message, "")
        }
        enum CodingKeys: String, CodingKey { case code, message }
    }
    var error: Detail?
}
