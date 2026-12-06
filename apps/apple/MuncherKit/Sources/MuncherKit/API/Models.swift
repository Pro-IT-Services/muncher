import Foundation

// The parts of Muncher's /api/v1 (internal/api/openapi.yaml) the apps use. Fields the apps do
// not need are left out; unknown fields are ignored, and missing ones take the defaults below,
// so the server can add or drop optional fields.

extension KeyedDecodingContainer {
    /// The value, or `fallback` when the key is missing or null.
    func get<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }
}

public struct SystemInfo: Codable, Sendable, Equatable {
    public var name = ""
    public var version = ""
    /// "setup" until the server's first-run setup is done.
    public var mode = ""
    public init() {}
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        name = try c.get(.name, "")
        version = try c.get(.version, "")
        mode = try c.get(.mode, "")
    }
}

public struct DeviceInfo: Codable, Sendable, Equatable {
    public var id: String
    public var name: String
    public var client: String
    public var version: String
    public var platform: String
    public init(id: String, name: String, client: String, version: String, platform: String) {
        self.id = id; self.name = name; self.client = client; self.version = version; self.platform = platform
    }
}

public struct User: Codable, Sendable, Equatable {
    public var id: String
    public var username: String
    public var displayName = ""
    public var role = "user"
    /// The account must turn on two-factor sign-in (in the web app) before anything else works.
    public var mustSetUpTwoFactor = false
    public init(id: String, username: String, displayName: String = "") {
        self.id = id; self.username = username; self.displayName = displayName
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        username = try c.get(.username, "")
        displayName = try c.get(.displayName, "")
        role = try c.get(.role, "user")
        mustSetUpTwoFactor = try c.get(.mustSetUpTwoFactor, false)
    }
}

public struct SignedIn: Codable, Sendable, Equatable {
    public var token: String
    public var user: User?
    public var deviceId = ""
    /// The account may do nothing until it turns on two-factor sign-in.
    public var mustSetUpTwoFactor = false
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        token = try c.get(.token, "")
        user = try c.decodeIfPresent(User.self, forKey: .user)
        deviceId = try c.get(.deviceId, "")
        mustSetUpTwoFactor = try c.get(.mustSetUpTwoFactor, false) || user?.mustSetUpTwoFactor == true
    }
}

public struct DeviceCode: Codable, Sendable, Equatable {
    public var deviceCode: String
    public var userCode: String
    public var verificationPath = "/link"
    public var expiresIn = 600
    public var interval = 5
    public init(deviceCode: String, userCode: String) {
        self.deviceCode = deviceCode; self.userCode = userCode
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        deviceCode = try c.decode(String.self, forKey: .deviceCode)
        userCode = try c.decode(String.self, forKey: .userCode)
        verificationPath = try c.get(.verificationPath, "/link")
        expiresIn = try c.get(.expiresIn, 600)
        interval = try c.get(.interval, 5)
    }
}

public struct Library: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    public var name: String
    public var kind: String
    public init(id: String, name: String, kind: String) {
        self.id = id; self.name = name; self.kind = kind
    }
    /// Movies, shows, anime and documentaries: what these apps open in this release.
    public var isVideo: Bool { ["movie", "show", "anime", "documentary"].contains(kind) }
}

/// A title as a row or grid shows it.
public struct Card: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    public var kind: String
    public var title = ""
    public var year: Int?
    public var indexNumber: Int?
    public var parentIndexNumber: Int?
    public var runtimeMs: Int64?
    public var showId: String?
    public var showTitle: String?
    public var played = false
    public var positionMs: Int64 = 0
    public var episodeCount: Int?
    public var unplayedCount: Int?
    public var posterId: String?
    public var backdropId: String?
    /// Home: the next episode of a show being watched, not started yet.
    public var nextUp = false
    /// An unwatched episode whose title the server held back ("Episode N") and whose still it
    /// left out: show the picture blurred.
    public var spoiler = false

    public init(id: String, kind: String, title: String = "") {
        self.id = id; self.kind = kind; self.title = title
    }

    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        kind = try c.get(.kind, "")
        title = try c.get(.title, "")
        year = try c.decodeIfPresent(Int.self, forKey: .year)
        indexNumber = try c.decodeIfPresent(Int.self, forKey: .indexNumber)
        parentIndexNumber = try c.decodeIfPresent(Int.self, forKey: .parentIndexNumber)
        runtimeMs = try c.decodeIfPresent(Int64.self, forKey: .runtimeMs)
        showId = try c.decodeIfPresent(String.self, forKey: .showId)
        showTitle = try c.decodeIfPresent(String.self, forKey: .showTitle)
        played = try c.get(.played, false)
        positionMs = try c.get(.positionMs, 0)
        episodeCount = try c.decodeIfPresent(Int.self, forKey: .episodeCount)
        unplayedCount = try c.decodeIfPresent(Int.self, forKey: .unplayedCount)
        posterId = try c.decodeIfPresent(String.self, forKey: .posterId)
        backdropId = try c.decodeIfPresent(String.self, forKey: .backdropId)
        nextUp = try c.get(.nextUp, false)
        spoiler = try c.get(.spoiler, false)
    }
}

public struct Home: Codable, Sendable {
    public var continueWatching: [Card] = []
    public var recentlyAdded: [Card] = []
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        continueWatching = try c.get(.continueWatching, [])
        recentlyAdded = try c.get(.recentlyAdded, [])
    }
}

public struct ItemPage: Codable, Sendable {
    public var total = 0
    public var items: [Card] = []
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        total = try c.get(.total, 0)
        items = try c.get(.items, [])
    }
}

/// Titles, episodes and people that match a search (people only when searching everywhere).
public struct SearchResult: Codable, Sendable {
    public var items: [Card] = []
    public var people: [PersonHit] = []
    public init(items: [Card] = [], people: [PersonHit] = []) {
        self.items = items; self.people = people
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        items = try c.get(.items, [])
        people = try c.get(.people, [])
    }
}

public struct PersonHit: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    public var name = ""
    public var imageId: String?
    /// How many titles here they are credited in.
    public var credits = 0
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.get(.name, "")
        imageId = try c.decodeIfPresent(String.self, forKey: .imageId)
        credits = try c.get(.credits, 0)
    }
}

/// A person and the titles here they appear in.
public struct Person: Codable, Sendable {
    public var id: String
    public var name = ""
    public var birthday: String?
    public var biography: String?
    public var imageId: String?
    public var items: [Card] = []
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.get(.name, "")
        birthday = try c.decodeIfPresent(String.self, forKey: .birthday)
        biography = try c.decodeIfPresent(String.self, forKey: .biography)
        imageId = try c.decodeIfPresent(String.self, forKey: .imageId)
        items = try c.get(.items, [])
    }
}

public struct UserData: Codable, Sendable, Equatable {
    public var played = false
    public var playCount = 0
    public var positionMs: Int64 = 0
    public var favorite = false
    /// Thumbs: 1 up, -1 down, 0 none.
    public var rating = 0
    /// Movies and shows: on the person's watchlist.
    public var watchlist = false
    /// The title (an episode's show) is hidden from Continue Watching.
    public var hiddenFromContinue = false
    public init() {}
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        played = try c.get(.played, false)
        playCount = try c.get(.playCount, 0)
        positionMs = try c.get(.positionMs, 0)
        favorite = try c.get(.favorite, false)
        rating = try c.get(.rating, 0)
        watchlist = try c.get(.watchlist, false)
        hiddenFromContinue = try c.get(.hiddenFromContinue, false)
    }
}

public struct Credit: Codable, Sendable, Hashable {
    public var personId = ""
    public var name = ""
    public var role = ""
    public var character = ""
    public var imageId: String?
    public init(name: String, role: String = "") {
        self.name = name; self.role = role
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        personId = try c.get(.personId, "")
        name = try c.get(.name, "")
        role = try c.get(.role, "")
        character = try c.get(.character, "")
        imageId = try c.decodeIfPresent(String.self, forKey: .imageId)
    }
}

public struct Stream: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    public var index = 0
    /// video, audio or subtitle
    public var kind: String
    public var codec = ""
    public var profile = ""
    public var language = ""
    public var title = ""
    public var isDefault = false
    public var forced = false
    public var external = false
    public var width = 0
    public var height = 0
    public var hdrFormat = ""
    public var channels = 0

    enum CodingKeys: String, CodingKey {
        case id, index, kind, codec, profile, language, title, forced, external, width, height, hdrFormat, channels
        case isDefault = "default"
    }

    public init(id: String, kind: String, language: String = "", title: String = "", isDefault: Bool = false, forced: Bool = false, codec: String = "", channels: Int = 0, profile: String = "") {
        self.id = id; self.kind = kind; self.language = language; self.title = title
        self.isDefault = isDefault; self.forced = forced; self.codec = codec; self.channels = channels; self.profile = profile
    }

    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        index = try c.get(.index, 0)
        kind = try c.get(.kind, "")
        codec = try c.get(.codec, "")
        profile = try c.get(.profile, "")
        language = try c.get(.language, "")
        title = try c.get(.title, "")
        isDefault = try c.get(.isDefault, false)
        forced = try c.get(.forced, false)
        external = try c.get(.external, false)
        width = try c.get(.width, 0)
        height = try c.get(.height, 0)
        hdrFormat = try c.get(.hdrFormat, "")
        channels = try c.get(.channels, 0)
    }
}

public struct MediaFile: Codable, Sendable, Hashable {
    public var id: String
    public var container = ""
    public var durationMs: Int64 = 0
    public var missing = false
    public var streams: [Stream] = []
    public init(id: String, streams: [Stream]) {
        self.id = id; self.streams = streams
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        container = try c.get(.container, "")
        durationMs = try c.get(.durationMs, 0)
        missing = try c.get(.missing, false)
        streams = try c.get(.streams, [])
    }
}

/// One copy of a title (for example 4K and 1080p), made of one or more files.
public struct Version: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    public var label = ""
    public var width = 0
    public var height = 0
    public var hdrFormat = ""
    public var files: [MediaFile] = []
    public init(id: String, label: String = "", width: Int = 0, height: Int = 0, hdrFormat: String = "", files: [MediaFile] = []) {
        self.id = id; self.label = label; self.width = width; self.height = height; self.hdrFormat = hdrFormat; self.files = files
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        label = try c.get(.label, "")
        width = try c.get(.width, 0)
        height = try c.get(.height, 0)
        hdrFormat = try c.get(.hdrFormat, "")
        files = try c.get(.files, [])
    }
    /// The streams of the first file: what the audio and subtitle menus list.
    public var streams: [Stream] { files.first?.streams ?? [] }
}

public struct Rating: Codable, Sendable, Hashable {
    /// imdb (0-10), rotten_tomatoes or metacritic (0-100)
    public var source = ""
    public var value = 0.0
    public init(source: String, value: Double) {
        self.source = source; self.value = value
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        source = try c.get(.source, "")
        value = try c.get(.value, 0)
    }
}

/// A title's page: everything about a movie, show, season or episode.
public struct ItemDetail: Codable, Sendable, Identifiable {
    public var id: String
    public var kind: String
    public var libraryId = ""
    public var title = ""
    public var originalTitle = ""
    public var communityRating: Double?
    public var ratings: [Rating] = []
    public var studios: [String] = []
    public var networks: [String] = []
    /// Genres in the viewer's language, by their stored name.
    public var genreNames: [String: String] = [:]
    public var year: Int?
    public var indexNumber: Int?
    public var parentIndexNumber: Int?
    public var runtimeMs: Int64?
    public var overview = ""
    public var tagline = ""
    public var contentRating = ""
    public var posterId: String?
    public var backdropId: String?
    public var logoId: String?
    public var stillId: String?
    public var genres: [String] = []
    public var cast: [Credit] = []
    public var crew: [Credit] = []
    public var userData: UserData?
    public var children: [Card] = []
    public var nextUp: Card?
    public var versions: [Version] = []
    /// An episode's or season's show.
    public var show: ShowRef?

    public init(id: String, kind: String) {
        self.id = id; self.kind = kind
    }

    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        kind = try c.get(.kind, "")
        libraryId = try c.get(.libraryId, "")
        title = try c.get(.title, "")
        originalTitle = try c.get(.originalTitle, "")
        communityRating = try c.decodeIfPresent(Double.self, forKey: .communityRating)
        ratings = try c.get(.ratings, [])
        studios = try c.get(.studios, [])
        networks = try c.get(.networks, [])
        genreNames = try c.get(.genreNames, [:])
        year = try c.decodeIfPresent(Int.self, forKey: .year)
        indexNumber = try c.decodeIfPresent(Int.self, forKey: .indexNumber)
        parentIndexNumber = try c.decodeIfPresent(Int.self, forKey: .parentIndexNumber)
        runtimeMs = try c.decodeIfPresent(Int64.self, forKey: .runtimeMs)
        overview = try c.get(.overview, "")
        tagline = try c.get(.tagline, "")
        contentRating = try c.get(.contentRating, "")
        posterId = try c.decodeIfPresent(String.self, forKey: .posterId)
        backdropId = try c.decodeIfPresent(String.self, forKey: .backdropId)
        logoId = try c.decodeIfPresent(String.self, forKey: .logoId)
        stillId = try c.decodeIfPresent(String.self, forKey: .stillId)
        genres = try c.get(.genres, [])
        cast = try c.get(.cast, [])
        crew = try c.get(.crew, [])
        userData = try c.decodeIfPresent(UserData.self, forKey: .userData)
        children = try c.get(.children, [])
        nextUp = try c.decodeIfPresent(Card.self, forKey: .nextUp)
        versions = try c.get(.versions, [])
        show = try c.decodeIfPresent(ShowRef.self, forKey: .show)
    }
}

/// The show an episode or season belongs to.
public struct ShowRef: Codable, Sendable, Hashable {
    public var id: String
    public var title = ""
    public init(id: String, title: String = "") { self.id = id; self.title = title }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.get(.title, "")
    }
}

/// One entry of the person's watchlist: a library title (with `card`), or a title added from
/// Discover that is still waiting for the library (with `posterUrl`, an absolute address).
public struct WatchlistEntry: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    public var kind = ""
    public var title = ""
    public var itemId: String?
    public var card: Card?
    public var year: Int?
    public var posterUrl: String?
    public var arrived = false
    public init(id: String, title: String = "", card: Card? = nil) {
        self.id = id; self.title = title; self.card = card
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        kind = try c.get(.kind, "")
        title = try c.get(.title, "")
        itemId = try c.decodeIfPresent(String.self, forKey: .itemId)
        card = try c.decodeIfPresent(Card.self, forKey: .card)
        year = try c.decodeIfPresent(Int.self, forKey: .year)
        posterUrl = try c.decodeIfPresent(String.self, forKey: .posterUrl)
        arrived = try c.get(.arrived, false)
    }
}

struct WatchlistAnswer: Decodable {
    var items: [WatchlistEntry] = []
    init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        items = try c.get(.items, [])
    }
    enum CodingKeys: String, CodingKey { case items }
}

/// Aired episodes of a show or season that the library lacks, by season. `enabled` is false
/// unless the person switched it on; `unavailable` when the server could not check.
public struct MissingEpisodes: Codable, Sendable, Equatable {
    public struct Episode: Codable, Sendable, Hashable {
        public var number = 0
        public var title: String?
        public var airDate: String?
        public init(number: Int, title: String? = nil, airDate: String? = nil) {
            self.number = number; self.title = title; self.airDate = airDate
        }
        public init(from d: Decoder) throws {
            let c = try d.container(keyedBy: CodingKeys.self)
            number = try c.get(.number, 0)
            title = try c.decodeIfPresent(String.self, forKey: .title)
            airDate = try c.decodeIfPresent(String.self, forKey: .airDate)
        }
    }
    public struct Season: Codable, Sendable, Hashable {
        public var season = 0
        public var episodes: [Episode] = []
        public init(season: Int, episodes: [Episode]) { self.season = season; self.episodes = episodes }
        public init(from d: Decoder) throws {
            let c = try d.container(keyedBy: CodingKeys.self)
            season = try c.get(.season, 0)
            episodes = try c.get(.episodes, [])
        }
    }
    public var enabled = false
    public var unavailable = false
    public var seasons: [Season] = []
    public init() {}
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        enabled = try c.get(.enabled, false)
        unavailable = try c.get(.unavailable, false)
        seasons = try c.get(.seasons, [])
    }
}

/// What a client plays. Codec names are ffprobe's (h264, hevc, av1, aac, ac3 …).
public struct DeviceProfile: Codable, Sendable, Equatable {
    public var name: String
    public var containers: [String]
    public var video: [String: VideoCaps]
    public var audio: [String: AudioCaps]
    public var hlsVideo: [String]
    public var hlsAudio: [String]
    public var audioTrackSwitch = true
    public var textSubtitles = true
    public var imageSubtitles = false
    public init(name: String, containers: [String], video: [String: VideoCaps], audio: [String: AudioCaps], hlsVideo: [String], hlsAudio: [String]) {
        self.name = name; self.containers = containers; self.video = video; self.audio = audio
        self.hlsVideo = hlsVideo; self.hlsAudio = hlsAudio
    }
}

public struct VideoCaps: Codable, Sendable, Equatable {
    public var profiles: [String]?
    public var maxLevel: Int?
    public var maxBitDepth: Int?
    public var hdr: [String]?
    public var maxWidth: Int?
    public var maxHeight: Int?
    public init(profiles: [String]? = nil, maxLevel: Int? = nil, maxBitDepth: Int? = nil, hdr: [String]? = nil, maxWidth: Int? = nil, maxHeight: Int? = nil) {
        self.profiles = profiles; self.maxLevel = maxLevel; self.maxBitDepth = maxBitDepth
        self.hdr = hdr; self.maxWidth = maxWidth; self.maxHeight = maxHeight
    }
}

public struct AudioCaps: Codable, Sendable, Equatable {
    public var maxChannels: Int?
    public init(maxChannels: Int? = nil) { self.maxChannels = maxChannels }
}

public struct PlaybackRequest: Codable, Sendable {
    public var versionId: String?
    public var audioStreamId: String?
    public var subtitleStreamId: String?
    public var startMs: Int64 = 0
    public var profile: DeviceProfile?
    /// A level id (original, 1080p, 720p, 720p-low, 480p); left out for Auto, so the server
    /// starts at the person's default for this connection. The server holds the admin's ceiling.
    public var quality: String?
    public init(versionId: String? = nil, audioStreamId: String? = nil, subtitleStreamId: String? = nil, startMs: Int64 = 0, profile: DeviceProfile? = nil, quality: Quality? = nil) {
        self.versionId = versionId; self.audioStreamId = audioStreamId; self.subtitleStreamId = subtitleStreamId
        self.startMs = startMs; self.profile = profile
        self.quality = quality == nil || quality == .auto ? nil : quality!.id
    }
}

public struct PlaybackSubtitle: Codable, Sendable {
    public var id = ""
    /// vtt: load `url` as WebVTT; embedded: the track is inside the file; burn: drawn into the video.
    public var mode = ""
    public var url: String?
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.get(.id, "")
        mode = try c.get(.mode, "")
        url = try c.decodeIfPresent(String.self, forKey: .url)
    }
}

public struct Marker: Codable, Sendable, Hashable {
    /// intro, recap, credits …
    public var kind: String
    public var startMs: Int64
    public var endMs: Int64
    public init(kind: String, startMs: Int64, endMs: Int64) {
        self.kind = kind; self.startMs = startMs; self.endMs = endMs
    }
}

public struct PlaybackStart: Codable, Sendable {
    public var playId = ""
    public var sessionId: String?
    /// direct, remux or transcode
    public var method = ""
    public var reasons: [String] = []
    public var url: String
    public var hls = false
    public var durationMs: Int64 = 0
    public var subtitle: PlaybackSubtitle?
    public var markers: [Marker] = []
    /// Seek preview pictures, when the server has made them for this file.
    public var trickplay: Trickplay?
    /// The level the stream started at, after the ceiling for this connection.
    public var quality: String?
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        playId = try c.get(.playId, "")
        sessionId = try c.decodeIfPresent(String.self, forKey: .sessionId)
        method = try c.get(.method, "")
        reasons = try c.get(.reasons, [])
        url = try c.decode(String.self, forKey: .url)
        hls = try c.get(.hls, false)
        durationMs = try c.get(.durationMs, 0)
        subtitle = try c.decodeIfPresent(PlaybackSubtitle.self, forKey: .subtitle)
        markers = try c.get(.markers, [])
        trickplay = try c.decodeIfPresent(Trickplay.self, forKey: .trickplay)
        quality = try c.decodeIfPresent(String.self, forKey: .quality)
    }
}

/// Seek preview pictures: sheets of cols × rows pictures, one every `intervalMs`; `{n}` in `url`
/// is the sheet, from 0.
public struct Trickplay: Codable, Sendable, Equatable {
    public var width: Int
    public var height: Int
    public var intervalMs: Int64
    public var cols: Int
    public var rows: Int
    public var count: Int
    public var url: String

    public init(width: Int, height: Int, intervalMs: Int64, cols: Int, rows: Int, count: Int, url: String) {
        self.width = width; self.height = height; self.intervalMs = intervalMs
        self.cols = cols; self.rows = rows; self.count = count; self.url = url
    }

    /// Where the picture for a moment is: its sheet's path, and its column and row there.
    public func tile(atMs ms: Int64) -> (sheet: String, col: Int, row: Int)? {
        guard count > 0, cols > 0, rows > 0, intervalMs > 0 else { return nil }
        let i = min(count - 1, max(0, Int(ms / intervalMs)))
        let perSheet = cols * rows
        let inSheet = i % perSheet
        return (url.replacingOccurrences(of: "{n}", with: String(i / perSheet)), inSheet % cols, inSheet / cols)
    }
}

public struct SubtitleStyle: Codable, Sendable, Equatable {
    /// Percent of the normal size, 50 to 200.
    public var size = 100
    /// Gap under the lowest line, percent of the picture's height, 0 to 40.
    public var position = 8
    /// white, yellow, cyan or green
    public var color = "white"
    /// Opacity of a dark box behind the text, 0 for none.
    public var background = 0
    /// Dark edge and shadow around the letters.
    public var outline = true
    /// sans, serif or mono
    public var font = "sans"
    public init() {}
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        size = try c.get(.size, 100)
        position = try c.get(.position, 8)
        color = try c.get(.color, "white")
        background = try c.get(.background, 0)
        outline = try c.get(.outline, true)
        font = try c.get(.font, "sans")
    }
}

public struct Prefs: Codable, Sendable {
    public var audioLanguage = ""
    public var subtitleLanguage = ""
    /// off, forced or always
    public var subtitleMode = ""
    public var subtitleStyle: SubtitleStyle?
    public var serverSubtitleStyle: SubtitleStyle?
    /// Unwatched episodes come with only their number and no still.
    public var hideSpoilers = false
    /// Show and season pages list the aired episodes the library lacks.
    public var showMissingEpisodes = false
    /// Episodes that play in a row without input before the player asks "Are you still
    /// watching?", 0 to 20; 0 never asks.
    public var stillWatchingAfter = 3
    /// The skip buttons' and keys' lengths, 5 to 60 seconds.
    public var skipBackSeconds = 10
    public var skipForwardSeconds = 10
    /// Quality level ids; "" for none (the default: original; the ceiling: none).
    public var defaultQualityHome = ""
    public var defaultQualityAway = ""
    public var maxQualityHome = ""
    public var maxQualityAway = ""
    /// This connection counts as the home network.
    public var homeNetwork = false
    public init() {}
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        audioLanguage = try c.get(.audioLanguage, "")
        subtitleLanguage = try c.get(.subtitleLanguage, "")
        subtitleMode = try c.get(.subtitleMode, "")
        subtitleStyle = try c.decodeIfPresent(SubtitleStyle.self, forKey: .subtitleStyle)
        serverSubtitleStyle = try c.decodeIfPresent(SubtitleStyle.self, forKey: .serverSubtitleStyle)
        hideSpoilers = try c.get(.hideSpoilers, false)
        showMissingEpisodes = try c.get(.showMissingEpisodes, false)
        stillWatchingAfter = min(20, max(0, try c.get(.stillWatchingAfter, 3)))
        skipBackSeconds = min(60, max(5, try c.get(.skipBackSeconds, 10)))
        skipForwardSeconds = min(60, max(5, try c.get(.skipForwardSeconds, 10)))
        defaultQualityHome = try c.get(.defaultQualityHome, "")
        defaultQualityAway = try c.get(.defaultQualityAway, "")
        maxQualityHome = try c.get(.maxQualityHome, "")
        maxQualityAway = try c.get(.maxQualityAway, "")
        homeNetwork = try c.get(.homeNetwork, false)
    }
    /// The admin's quality ceiling for this connection ("" for none).
    public var qualityCeiling: String { homeNetwork ? maxQualityHome : maxQualityAway }
    /// The look to draw subtitles in: the person's own, else the server's, else the default.
    public var effectiveSubtitleStyle: SubtitleStyle { subtitleStyle ?? serverSubtitleStyle ?? SubtitleStyle() }
}
