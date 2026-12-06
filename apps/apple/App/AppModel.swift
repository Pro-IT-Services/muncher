import SwiftUI
import MuncherKit

/// What to play and from where; the player screen is shown while one is set.
struct PlayRequest: Identifiable, Hashable {
    let id = UUID()
    var itemId: String
    var startMs: Int64
    /// The version and tracks chosen on the title's page; nil leaves the choice to the player.
    var versionId: String?
    var audioId: String?
    var subtitleId: String?
}

/// Pages a navigation stack can open.
enum Route: Hashable {
    case item(String)
    case person(String)
    case library(Library)
    /// Searching one library (TV; a phone searches in the library's own page).
    case search(Library)
}

/// A signed-in server: the client, the person, and what the screens share.
@Observable
final class Session {
    let client: MuncherClient
    var user: User?
    var prefs: Prefs?
    var libraries: [Library] = []
    /// Bumped when the player has told the server where it stopped; pages showing progress reload.
    var progressSaved = 0
    let summaries: SummaryCache
    let images: ImageLoader

    init(client: MuncherClient) {
        self.client = client
        summaries = SummaryCache { [client] ids in try await client.summaries(ids) }
        images = ImageLoader(client: client)
    }

    /// Loads who is signed in, their preferences and the libraries; returns why the person
    /// could not be read, if it failed.
    func loadAccount() async -> Error? {
        async let prefs = try? client.prefs()
        async let libraries = try? client.libraries()
        var failure: Error?
        do { user = try await client.me() } catch { failure = error }
        self.prefs = await prefs
        if let libs = await libraries { self.libraries = libs.filter(\.isVideo) }
        return failure
    }
}

/// The app's state: the server, the session (nil before signing in), and what is playing.
@Observable
final class AppModel {
    private(set) var session: Session?
    var playing: PlayRequest?
    /// A page a link (muncher://item/ID) asked for; Home opens it.
    var pendingRoute: Route?
    /// Why the person was sent back to sign in (two-factor sign-in needed), shown there.
    var signInNotice = ""
    /// Episodes that started by themselves in a row (the up-next countdown) with no key press or
    /// touch since. Kept here, not in the player, which is made anew for every episode.
    private(set) var episodesInARow = 0

    static let twoFactorNeeded = "This account needs two-factor sign-in. Turn it on in Muncher's web app, then sign in again."

    /// The last server signed in to, offered again on the sign-in screen.
    var lastServer: String { UserDefaults.standard.string(forKey: Keys.server) ?? "" }

    init() {
        if let s = UserDefaults.standard.string(forKey: Keys.server), let url = URL(string: s), let token = Keychain.token(for: s) {
            start(MuncherClient(server: url, token: token))
        }
        #if DEBUG
        // Test runs can open a page at start: MUNCHER_OPEN=muncher://item/ID.
        if let link = ProcessInfo.processInfo.environment["MUNCHER_OPEN"].flatMap(URL.init(string:)) { open(link) }
        #endif
    }

    func signedIn(server: URL, _ answer: SignedIn) {
        UserDefaults.standard.set(server.absoluteString, forKey: Keys.server)
        Keychain.setToken(answer.token, for: server.absoluteString)
        start(MuncherClient(server: server, token: answer.token))
        if let user = answer.user { session?.user = user }
    }

    /// Signs in with an answer from the sign-in screen, unless the account must turn on
    /// two-factor sign-in first: then the sign-in screen says so, and no broken Home shows.
    func finishSignIn(server: URL, _ answer: SignedIn) async {
        var must = answer.mustSetUpTwoFactor
        let client = MuncherClient(server: server, token: answer.token)
        if !must {
            do { must = try await client.me().mustSetUpTwoFactor } catch let e as APIError where e.code == "2fa_setup_required" { must = true } catch {}
        }
        guard !must else {
            signInNotice = Self.twoFactorNeeded
            Task { try? await client.signOut() }
            return
        }
        signInNotice = ""
        signedIn(server: server, answer)
    }

    private func start(_ client: MuncherClient) {
        let s = Session(client: client)
        session = s
        Task {
            let failure = await s.loadAccount()
            guard session === s else { return }
            if s.user?.mustSetUpTwoFactor == true { needsTwoFactor() } else if let failure { check(failure) }
        }
    }

    /// The server wants two-factor sign-in turned on first: back to signing in, with the reason.
    func needsTwoFactor() {
        signOut()
        signInNotice = Self.twoFactorNeeded
    }

    func signOut() {
        guard let s = session else { return }
        Keychain.setToken(nil, for: s.client.server.absoluteString)
        session = nil
        playing = nil
        Task { try? await s.client.signOut() }
    }

    /// A call answered 401: the sign-in was revoked or ran out. 403 2fa_setup_required: the
    /// account must turn on two-factor sign-in first.
    func check(_ error: Error) {
        guard let e = error as? APIError else { return }
        if e.status == 401 { signOut() } else if e.code == "2fa_setup_required" { needsTwoFactor() }
    }

    /// Plays a title. Only the up-next countdown (`byCountdown`) adds to the episodes in a row;
    /// starting anything any other way means someone is there.
    func play(_ itemId: String, from startMs: Int64 = 0, version: String? = nil, audio: String? = nil, subtitle: String? = nil, byCountdown: Bool = false) {
        episodesInARow = byCountdown ? episodesInARow + 1 : 0
        playing = PlayRequest(itemId: itemId, startMs: startMs, versionId: version, audioId: audio, subtitleId: subtitle)
    }

    /// A key press or touch in the player: someone is watching.
    func sawInput() {
        if episodesInARow != 0 { episodesInARow = 0 }
    }

    /// muncher://item/ID, muncher://person/ID and muncher://play/ID?t=MS.
    func open(_ url: URL) {
        guard url.scheme == "muncher", session != nil else { return }
        let id = url.pathComponents.dropFirst().first ?? ""
        guard !id.isEmpty else { return }
        switch url.host() {
        case "item": pendingRoute = .item(id)
        case "person": pendingRoute = .person(id)
        case "play":
            let t = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?.first { $0.name == "t" }?.value
            play(id, from: t.flatMap(Int64.init) ?? 0)
        default: break
        }
    }

    /// This device as the server lists it under Account → Devices.
    static var device: DeviceInfo {
        let d = UserDefaults.standard
        var id = d.string(forKey: Keys.deviceId) ?? ""
        if id.isEmpty {
            id = UUID().uuidString.lowercased()
            d.set(id, forKey: Keys.deviceId)
        }
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
        #if os(tvOS)
        return DeviceInfo(id: id, name: UIDevice.current.name, client: "Muncher for Apple TV", version: version, platform: "tvos")
        #else
        let pad = UIDevice.current.userInterfaceIdiom == .pad
        return DeviceInfo(id: id, name: UIDevice.current.name, client: pad ? "Muncher for iPad" : "Muncher for iPhone", version: version, platform: pad ? "ipados" : "ios")
        #endif
    }

    private enum Keys {
        static let server = "server"
        static let deviceId = "deviceId"
    }
}
