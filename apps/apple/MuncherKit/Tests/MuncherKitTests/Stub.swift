import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
@testable import MuncherKit

/// Answers a test client's requests without a network: each test gets its own session whose
/// requests go to `respond`, and the requests it saw are kept for checking.
final class Stub: @unchecked Sendable {
    struct Seen { var method: String; var url: URL; var headers: [String: String]; var body: Data? }

    private let lock = NSLock()
    private var _seen: [Seen] = []
    let respond: @Sendable (URLRequest) -> (Int, String)

    var seen: [Seen] { lock.withLock { _seen } }

    init(_ respond: @escaping @Sendable (URLRequest) -> (Int, String)) { self.respond = respond }

    func record(_ r: URLRequest) {
        let body = r.httpBody ?? r.httpBodyStream.map(Self.read)
        lock.withLock { _seen.append(Seen(method: r.httpMethod ?? "GET", url: r.url!, headers: r.allHTTPHeaderFields ?? [:], body: body)) }
    }

    private static func read(_ s: InputStream) -> Data {
        s.open(); defer { s.close() }
        var out = Data()
        var buf = [UInt8](repeating: 0, count: 4096)
        while s.hasBytesAvailable {
            let n = s.read(&buf, maxLength: buf.count)
            if n <= 0 { break }
            out.append(buf, count: n)
        }
        return out
    }

    /// A client for `http://muncher.test/` whose calls this stub answers.
    func client(token: String? = "tok") -> MuncherClient {
        let id = UUID().uuidString
        StubProtocol.register(id, self)
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [StubProtocol.self]
        config.httpAdditionalHeaders = ["X-Stub": id]
        return MuncherClient(server: URL(string: "http://muncher.test/")!, token: token, session: URLSession(configuration: config))
    }
}

final class StubProtocol: URLProtocol, @unchecked Sendable {
    nonisolated(unsafe) private static var stubs: [String: Stub] = [:]
    private static let lock = NSLock()

    static func register(_ id: String, _ stub: Stub) { lock.withLock { stubs[id] = stub } }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let id = request.value(forHTTPHeaderField: "X-Stub"), let stub = Self.lock.withLock({ Self.stubs[id] }) else {
            client?.urlProtocol(self, didFailWithError: URLError(.cannotConnectToHost))
            return
        }
        stub.record(request)
        let (status, body) = stub.respond(request)
        let response = HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}
