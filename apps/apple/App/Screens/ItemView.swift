import SwiftUI
import MuncherKit

// A title's page: its backdrop, logo, facts, the buttons, then (for a show) its seasons and
// episodes, then the people behind it and the cast. The same layout as the Android and Samsung apps.

struct ItemView: View {
    var id: String
    @Environment(AppModel.self) private var app
    @State private var item: ItemDetail?
    @State private var missing: MissingEpisodes?
    @State private var error = ""

    var body: some View {
        Group {
            if let item {
                ItemPage(item: item, missing: missing)
            } else if !error.isEmpty {
                StatusView(text: error) { Task { await load() } }
            } else {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .task(id: id) { await load() }
        // Back from the player: progress and watched marks have changed.
        .onChange(of: app.session?.progressSaved) { Task { await load() } }
    }

    private func load() async {
        guard let s = app.session else { return }
        do {
            let detail = try await s.client.item(id)
            item = detail
            error = ""
            // Aired episodes the library lacks, for people who switched that on.
            if detail.kind == "show" || detail.kind == "season" {
                if s.prefs == nil { s.prefs = try? await s.client.prefs() }
                missing = s.prefs?.showMissingEpisodes == true ? try? await s.client.missingEpisodes(id) : nil
            }
        } catch is CancellationError {
        } catch {
            app.check(error)
            if item == nil { self.error = "Can't load this title: \(error.localizedDescription)" }
        }
    }
}

private struct ItemPage: View {
    var item: ItemDetail
    var missing: MissingEpisodes?

    var body: some View {
        ScrollView(.vertical) {
            VStack(alignment: .leading, spacing: Theme.isTV ? 40 : 20) {
                VStack(alignment: .leading, spacing: Theme.isTV ? 18 : 10) {
                    Header(item: item)
                }
                .frame(maxWidth: Theme.isTV ? 1000 : .infinity, alignment: .leading)
                .padding(.top, Theme.isTV ? 160 : 140)
                .padding(.horizontal, Theme.edge)
                if item.kind == "show" || item.kind == "season" {
                    ShowPart(show: item, missing: missing)
                } else {
                    PlayButtons(item: item).padding(.horizontal, Theme.edge)
                }
                if let overview = item.overview.nilIfBlank {
                    Text(overview)
                        .font(Theme.isTV ? .system(size: 26) : .system(size: 15))
                        .foregroundStyle(Theme.paperSoft)
                        .frame(maxWidth: Theme.isTV ? 1100 : .infinity, alignment: .leading)
                        .padding(.horizontal, Theme.edge)
                }
                People(item: item)
            }
            .padding(.bottom, Theme.isTV ? 60 : 30)
            .sidebarDoorway()
        }
        .scrollClipDisabled()
        .background(alignment: .top) { PageBackdrop(id: item.backdropId ?? item.stillId ?? item.posterId) }
    }
}

/// The backdrop behind the top of a page, fading into the ground.
private struct PageBackdrop: View {
    var id: String?

    var body: some View {
        GeometryReader { g in
            let height = Theme.isTV ? 900 : min(g.size.width * 0.75, 420)
            Artwork(id: id, size: Theme.isTV ? 1920 : 900)
                .frame(width: g.size.width, height: height)
                .overlay {
                    LinearGradient(colors: [Theme.ground.opacity(0.35), Theme.ground.opacity(0.75), Theme.ground], startPoint: .top, endPoint: .bottom)
                }
                #if os(tvOS)
                .overlay {
                    LinearGradient(colors: [Theme.ground.opacity(0.9), .clear], startPoint: .leading, endPoint: .init(x: 0.7, y: 0.5))
                }
                #endif
        }
        .ignoresSafeArea()
    }
}

/// Logo (or name), tagline, facts, scores and the picture and sound of the first version.
private struct Header: View {
    var item: ItemDetail

    var body: some View {
        if item.kind == "episode" {
            Text(item.title)
                .font(Theme.isTV ? .system(size: 64, weight: .heavy) : .system(size: 30, weight: .heavy))
                .foregroundStyle(Theme.paper)
            if let code = episodeLine {
                Text(code).foregroundStyle(Theme.quiet).font(Theme.isTV ? .system(size: 26, weight: .semibold) : .subheadline)
            }
        } else {
            Logo(name: item.title, detail: item)
            if !item.originalTitle.isEmpty, item.originalTitle != item.title, item.logoId == nil {
                Text(item.originalTitle).foregroundStyle(Theme.quiet).font(Theme.isTV ? .system(size: 22) : .footnote)
            }
        }
        if let tagline = item.tagline.nilIfBlank {
            Text(tagline).italic().foregroundStyle(Theme.paper)
                .font(Theme.isTV ? .system(size: 30) : .system(size: 16))
        }
        let ends = Details.endsAt(item)
        Flow(spacing: Theme.isTV ? 24 : 12) {
            ForEach(Details.meta(item), id: \.self) { Text($0).foregroundStyle(Theme.paperSoft) }
            if let ends, item.kind != "show", item.kind != "season" { Text(ends).foregroundStyle(Theme.accent) }
        }
        .font(Theme.isTV ? .system(size: 25, weight: .medium) : .system(size: 14, weight: .medium))
        let scores = Details.scores(item)
        let badges = Details.badges(item.versions.first)
        if !scores.isEmpty || !badges.isEmpty {
            Flow(spacing: Theme.isTV ? 14 : 8) {
                ForEach(scores, id: \.self) { s in
                    HStack(spacing: 6) {
                        Text(s.source).foregroundStyle(Theme.quiet)
                        Text(s.value).foregroundStyle(Theme.paper).bold()
                    }
                    .padding(.trailing, 8)
                }
                ForEach(badges, id: \.self) { b in
                    Text(b)
                        .foregroundStyle(Theme.paperSoft)
                        .padding(.horizontal, Theme.isTV ? 12 : 7)
                        .padding(.vertical, Theme.isTV ? 5 : 3)
                        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Theme.line, lineWidth: 2))
                }
            }
            .font(Theme.isTV ? .system(size: 21, weight: .semibold) : .system(size: 12, weight: .semibold))
        }
    }

    private var episodeLine: String? {
        var c = Card(id: item.id, kind: "episode")
        c.indexNumber = item.indexNumber
        c.parentIndexNumber = item.parentIndexNumber
        return Format.episodeCode(c)
    }
}

/// Play (or Resume and Play from start), the track choice, Watched and Favourite.
private struct PlayButtons: View {
    var item: ItemDetail
    @Environment(AppModel.self) private var app
    @State private var versionId: String?
    @State private var audioId: String?
    @State private var subtitleId: String?
    @State private var choosing = false

    var body: some View {
        let version = item.versions.first { $0.id == versionId } ?? item.versions.first
        let streams = version?.streams ?? []
        let fallback = Tracks.defaults(streams, prefs: app.session?.prefs)
        let audio = audioId ?? fallback.audioId
        let subtitle = subtitleId ?? fallback.subtitleId
        let position = item.userData?.positionMs ?? 0
        let hasChoices = item.versions.count > 1 || streams.contains { $0.kind == "audio" || $0.kind == "subtitle" }

        VStack(alignment: .leading, spacing: Theme.isTV ? 20 : 12) {
            ButtonRow {
                if position > 0 {
                    Button { play(position, version, audio, subtitle) } label: { Label("Resume from \(Format.clock(position))", systemImage: "play.fill") }
                        .buttonStyle(PillStyle(prominent: true))
                    Button("Play from start") { play(0, version, audio, subtitle) }
                        .buttonStyle(PillStyle())
                } else {
                    Button { play(0, version, audio, subtitle) } label: { Label("Play", systemImage: "play.fill") }
                        .buttonStyle(PillStyle(prominent: true))
                }
                if hasChoices {
                    IconButton(symbol: "captions.bubble", label: item.versions.count > 1 ? "Version, audio and subtitles" : "Audio and subtitles") { choosing = true }
                }
                WatchedButton(item: item)
                FavouriteButton(item: item)
                ThumbButtons(item: item)
                if item.kind == "movie" { WatchlistButton(item: item) }
            }
            if !streams.isEmpty {
                Text(Details.choiceLine(streams, audioId: audio, subtitleId: subtitle))
                    .font(Theme.isTV ? .system(size: 22) : .footnote)
                    .foregroundStyle(Theme.quiet)
            }
        }
        .sheet(isPresented: $choosing) {
            ChoiceSheet(versions: item.versions, version: version, streams: streams, audio: audio, subtitle: subtitle,
                        onVersion: { versionId = $0.id; audioId = nil; subtitleId = nil },
                        onAudio: { audioId = $0 }, onSubtitle: { subtitleId = $0 })
        }
    }

    private func play(_ at: Int64, _ version: Version?, _ audio: String, _ subtitle: String) {
        app.play(item.id, from: at, version: version?.id, audio: audio.nilIfBlank, subtitle: subtitle)
    }
}

/// Buttons side by side, wrapping on a narrow phone.
private struct ButtonRow<Content: View>: View {
    @ViewBuilder var content: () -> Content
    var body: some View {
        Flow(spacing: Theme.isTV ? 20 : 10) { content() }
        #if os(tvOS)
        .focusSection()
        #endif
    }
}

/// A round button with an icon; its name is its accessibility label.
struct IconButton: View {
    var symbol: String
    var label: String
    var on = false
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(Theme.isTV ? .system(size: 30, weight: .semibold) : .system(size: 17, weight: .semibold))
                .frame(width: Theme.isTV ? 40 : 22, height: Theme.isTV ? 40 : 22)
        }
        .buttonStyle(RoundStyle(on: on))
        .accessibilityLabel(label)
    }

    private struct RoundStyle: ButtonStyle {
        var on: Bool
        func makeBody(configuration: Configuration) -> some View { Round(configuration: configuration, on: on) }
        struct Round: View {
            let configuration: Configuration
            let on: Bool
            @Environment(\.isFocused) private var focused
            var body: some View {
                configuration.label
                    .padding(Theme.isTV ? 16 : 11)
                    .foregroundStyle(focused ? Theme.ink : on ? Theme.accent : Theme.paper)
                    .background(focused ? Theme.accent : Theme.paper.opacity(0.12), in: Circle())
                    .scaleEffect(Theme.isTV && focused ? 1.08 : 1)
                    .opacity(configuration.isPressed ? 0.7 : 1)
                    .animation(.easeOut(duration: 0.14), value: focused)
            }
        }
    }
}

/// Watched or not: shows and seasons mark every episode.
private struct WatchedButton: View {
    var item: ItemDetail
    @Environment(AppModel.self) private var app
    @State private var played: Bool?

    var body: some View {
        let on = played ?? (item.userData?.played ?? false)
        IconButton(symbol: "checkmark", label: on ? "Watched" : "Mark as watched", on: on) {
            played = !on
            Task {
                do { try await app.session?.client.setPlayed(item.id, !on) } catch { played = on }
            }
        }
    }
}

private struct FavouriteButton: View {
    var item: ItemDetail
    @Environment(AppModel.self) private var app
    @State private var favourite: Bool?

    var body: some View {
        let on = favourite ?? (item.userData?.favorite ?? false)
        IconButton(symbol: on ? "heart.fill" : "heart", label: on ? "In favourites" : "Add to favourites", on: on) {
            favourite = !on
            Task {
                do { favourite = try await app.session?.client.setFavorite(item.id, !on) } catch { favourite = on }
            }
        }
    }
}

/// Thumbs up and down: the one that is on is filled; pressing it again takes it back.
private struct ThumbButtons: View {
    var item: ItemDetail
    @Environment(AppModel.self) private var app
    @State private var rating: Int?

    var body: some View {
        let now = rating ?? (item.userData?.rating ?? 0)
        IconButton(symbol: now == 1 ? "hand.thumbsup.fill" : "hand.thumbsup", label: "I like this", on: now == 1) { rate(now == 1 ? 0 : 1, was: now) }
        IconButton(symbol: now == -1 ? "hand.thumbsdown.fill" : "hand.thumbsdown", label: "I don't like this", on: now == -1) { rate(now == -1 ? 0 : -1, was: now) }
    }

    private func rate(_ value: Int, was: Int) {
        rating = value
        Task {
            do {
                if let saved = try await app.session?.client.setRating(item.id, value) { rating = saved }
            } catch {
                rating = was
                app.check(error)
            }
        }
    }
}

/// "Add to watchlist", or "On your watchlist" with a filled icon (movies and shows).
private struct WatchlistButton: View {
    var item: ItemDetail
    @Environment(AppModel.self) private var app
    @State private var on: Bool?

    var body: some View {
        let now = on ?? (item.userData?.watchlist ?? false)
        Button {
            on = !now
            Task {
                do {
                    if let saved = try await app.session?.client.setWatchlist(item.id, !now) { on = saved }
                } catch {
                    on = now
                    app.check(error)
                }
            }
        } label: {
            Label(now ? "On your watchlist" : "Add to watchlist", systemImage: now ? "bookmark.fill" : "bookmark")
        }
        .buttonStyle(PillStyle())
    }
}

/// Version, audio and subtitles, chosen before playing.
private struct ChoiceSheet: View {
    var versions: [Version]
    var version: Version?
    var streams: [MuncherKit.Stream]
    var audio: String
    var subtitle: String
    var onVersion: (Version) -> Void
    var onAudio: (String) -> Void
    var onSubtitle: (String) -> Void
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        let audios = streams.filter { $0.kind == "audio" }
        let subs = streams.filter { $0.kind == "subtitle" }
        NavigationStack {
            List {
                if versions.count > 1 {
                    Section("Version") {
                        ForEach(Array(versions.enumerated()), id: \.element.id) { i, v in
                            row(Details.versionName(v, index: i), chosen: v.id == version?.id) { onVersion(v) }
                        }
                    }
                }
                if !audios.isEmpty {
                    Section("Audio") {
                        ForEach(audios) { a in
                            let chosen = a.id == audio || (audio.isEmpty && (a.isDefault || (!audios.contains { $0.isDefault } && a.id == audios.first?.id)))
                            row(Tracks.label(a), chosen: chosen) { onAudio(a.id) }
                        }
                    }
                }
                Section("Subtitles") {
                    row("Off", chosen: subtitle.isEmpty) { onSubtitle("") }
                    ForEach(subs) { s in row(Tracks.label(s), chosen: s.id == subtitle) { onSubtitle(s.id) } }
                }
            }
            .navigationTitle(versions.count > 1 ? "Version, audio and subtitles" : "Audio and subtitles")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
            #endif
        }
        #if os(iOS)
        .presentationDetents([.medium, .large])
        #endif
    }

    private func row(_ label: String, chosen: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack {
                Text(label)
                Spacer()
                if chosen { Image(systemName: "checkmark").foregroundStyle(Theme.accent) }
            }
        }
    }
}

/// A show's next episode, its seasons, and the chosen season's episodes, with the episodes the
/// library lacks (greyed) when the person asked for them.
private struct ShowPart: View {
    var show: ItemDetail
    var missing: MissingEpisodes?
    @Environment(AppModel.self) private var app
    @State private var season: Card?
    @State private var episodes: [Card] = []

    var body: some View {
        let seasons = show.children.filter { $0.kind == "season" }
        VStack(alignment: .leading, spacing: Theme.isTV ? 30 : 16) {
            VStack(alignment: .leading, spacing: Theme.isTV ? 14 : 8) {
                ButtonRow {
                    if let next = show.nextUp {
                        Button { app.play(next.id, from: next.positionMs) } label: {
                            Label("\(next.positionMs > 0 ? "Resume" : "Play") \(Format.episodeCode(next) ?? "")", systemImage: "play.fill")
                        }
                        .buttonStyle(PillStyle(prominent: true))
                    }
                    WatchedButton(item: show)
                    FavouriteButton(item: show)
                    if show.kind == "show" {
                        ThumbButtons(item: show)
                        WatchlistButton(item: show)
                    }
                }
                if let next = show.nextUp {
                    Text("Next: \(next.title)\(Format.timeLeft(next).map { "  ·  \($0)" } ?? "")")
                        .font(Theme.isTV ? .system(size: 22) : .footnote)
                        .foregroundStyle(Theme.quiet)
                }
            }
            .padding(.horizontal, Theme.edge)

            if seasons.count > 1 {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: Theme.isTV ? 16 : 8) {
                        ForEach(seasons) { s in
                            Button(s.title.nilIfBlank ?? "Season \(s.indexNumber ?? 0)") { season = s }
                                .buttonStyle(PillStyle(prominent: s.id == season?.id))
                        }
                    }
                    .padding(.horizontal, Theme.edge)
                    .padding(.vertical, Theme.isTV ? 14 : 0)
                }
                .scrollClipDisabled()
                #if os(tvOS)
                .focusSection()
                #endif
            } else if let only = seasons.first {
                Text(only.title.nilIfBlank ?? "Season 1")
                    .font(Theme.isTV ? .system(size: 32, weight: .bold) : .system(size: 18, weight: .bold))
                    .foregroundStyle(Theme.paper)
                    .padding(.horizontal, Theme.edge)
            }
            let fallbackArt = show.backdropId ?? show.posterId
            let gaps = missingHere(seasons)
            LazyVStack(alignment: .leading, spacing: Theme.isTV ? 12 : 4) {
                ForEach(episodes) { ep in
                    EpisodeRow(episode: ep, fallbackArt: fallbackArt) { app.play(ep.id, from: ep.played ? 0 : ep.positionMs) }
                }
                ForEach(gaps.here, id: \.number) { MissingRow(episode: $0) }
            }
            .padding(.horizontal, Theme.isTV ? 0 : max(0, Theme.edge - 8))
            #if os(tvOS)
            .focusSection()
            #endif
            // Whole seasons the library doesn't have.
            ForEach(gaps.elsewhere, id: \.season) { s in
                VStack(alignment: .leading, spacing: Theme.isTV ? 12 : 4) {
                    Text("Season \(s.season)")
                        .font(Theme.isTV ? .system(size: 28, weight: .bold) : .system(size: 16, weight: .bold))
                        .foregroundStyle(Theme.quiet)
                        .padding(.horizontal, Theme.edge)
                    ForEach(s.episodes, id: \.number) { MissingRow(episode: $0) }
                        .padding(.horizontal, Theme.isTV ? 0 : max(0, Theme.edge - 8))
                }
            }
            if missing?.unavailable == true {
                Text("Missing episodes could not be checked")
                    .font(Theme.isTV ? .system(size: 22) : .footnote)
                    .foregroundStyle(Theme.quiet)
                    .padding(.horizontal, Theme.edge)
            }
        }
        .task(id: show.id) {
            if season == nil {
                season = show.nextUp.flatMap { up in seasons.first { $0.indexNumber == up.parentIndexNumber } } ?? seasons.first
            }
            if seasons.isEmpty { episodes = show.children.filter { $0.kind == "episode" } }
        }
        .task(id: season?.id) {
            guard let s = season, let session = app.session else { return }
            if let eps = try? await session.client.children(s.id) {
                episodes = eps
                await session.summaries.load(eps.map(\.id))
            }
        }
    }

    /// The missing episodes shown under the chosen season's own (all of them on a season's
    /// page), and those of seasons the library doesn't have at all.
    private func missingHere(_ seasons: [Card]) -> (here: [MissingEpisodes.Episode], elsewhere: [MissingEpisodes.Season]) {
        guard let missing, missing.enabled else { return ([], []) }
        if seasons.isEmpty { return (missing.seasons.flatMap(\.episodes), []) }
        let shown = season?.indexNumber
        let have = Set(seasons.compactMap(\.indexNumber))
        return (missing.seasons.filter { $0.season == shown }.flatMap(\.episodes),
                missing.seasons.filter { !have.contains($0.season) && !$0.episodes.isEmpty })
    }
}

/// An aired episode the library lacks: greyed, not playable.
private struct MissingRow: View {
    var episode: MissingEpisodes.Episode

    var body: some View {
        let name = episode.title?.nilIfBlank.map { "E\(episode.number) · \($0)" } ?? "Episode \(episode.number)"
        let line = [episode.airDate.flatMap(Self.day), "Not in the library"].compactMap { $0 }.joined(separator: "  ·  ")
        VStack(alignment: .leading, spacing: Theme.isTV ? 6 : 3) {
            Text(name)
                .font(Theme.isTV ? .system(size: 26, weight: .semibold) : .system(size: 15, weight: .semibold))
                .foregroundStyle(Theme.paperSoft)
                .lineLimit(1)
            Text(line)
                .font(Theme.isTV ? .system(size: 21) : .caption)
                .foregroundStyle(Theme.quiet)
        }
        .padding(Theme.isTV ? 16 : 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .opacity(0.6)
        .accessibilityElement(children: .combine)
        #if os(tvOS)
        // Reachable with the remote, so the list scrolls to it; choosing it does nothing.
        .modifier(MissingFocus())
        .focusable()
        #endif
    }

    /// "1 Feb 2024" in the device's language, from a date (any time part is ignored).
    static func day(_ s: String) -> String? {
        let parts = s.prefix(10).split(separator: "-").compactMap { Int($0) }
        guard parts.count == 3 else { return nil }
        var utc = Calendar(identifier: .gregorian)
        utc.timeZone = TimeZone(identifier: "UTC")!
        guard let date = utc.date(from: DateComponents(year: parts[0], month: parts[1], day: parts[2])) else { return nil }
        let f = DateFormatter()
        f.timeZone = utc.timeZone
        f.dateStyle = .medium
        f.timeStyle = .none
        return f.string(from: date)
    }

    #if os(tvOS)
    private struct MissingFocus: ViewModifier {
        @Environment(\.isFocused) private var focused
        func body(content: Content) -> some View {
            content
                .background(focused ? Theme.surface : .clear, in: RoundedRectangle(cornerRadius: 14))
                .overlay { if focused { RoundedRectangle(cornerRadius: 14).strokeBorder(Theme.line, lineWidth: 3) } }
        }
    }
    #endif
}

/// One episode: its still, number, name and story; choosing it plays it. A spoiler's picture is
/// blurred (the show's when the still was held back), and its story isn't shown.
private struct EpisodeRow: View {
    var episode: Card
    var fallbackArt: String?
    var action: () -> Void
    @Environment(AppModel.self) private var app

    var body: some View {
        let overview = episode.spoiler ? "" : app.session?.summaries[episode.id]?.overview ?? ""
        let stillWidth: CGFloat = Theme.isTV ? 320 : 140
        Button(action: action) {
            HStack(alignment: .center, spacing: Theme.isTV ? 30 : 12) {
                Artwork(id: episode.backdropId ?? (episode.spoiler ? fallbackArt : nil) ?? episode.posterId, size: stillWidth)
                    .frame(width: stillWidth, height: stillWidth * 9 / 16)
                    .spoilerBlur(episode.spoiler)
                    .overlay(alignment: .bottom) { ProgressLine(value: Format.progress(episode)) }
                    .clipShape(RoundedRectangle(cornerRadius: 8))
                VStack(alignment: .leading, spacing: Theme.isTV ? 6 : 3) {
                    Text(episodeLine)
                        .font(Theme.isTV ? .system(size: 21) : .caption)
                        .foregroundStyle(Theme.quiet)
                    Text(episode.title)
                        .font(Theme.isTV ? .system(size: 28, weight: .bold) : .system(size: 15, weight: .bold))
                        .foregroundStyle(Theme.paper)
                        .lineLimit(1)
                    if !overview.isEmpty {
                        Text(overview)
                            .font(Theme.isTV ? .system(size: 21) : .caption)
                            .foregroundStyle(Theme.paperSoft)
                            .lineLimit(Theme.isTV ? 2 : 3)
                    }
                }
                Spacer(minLength: 0)
                if episode.played {
                    Image(systemName: "checkmark").foregroundStyle(Theme.ok).font(Theme.isTV ? .title3 : .footnote)
                }
            }
            .padding(Theme.isTV ? 16 : 8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(RowStyle())
    }

    private var episodeLine: String {
        var parts = ["Episode \(episode.indexNumber.map(String.init) ?? "")"]
        if let r = episode.runtimeMs { parts.append(Format.duration(r)) }
        if let left = Format.timeLeft(episode) { parts.append(left) }
        return parts.joined(separator: "  ·  ")
    }

    /// A panel behind the focused row (TV), a dim while pressed (touch).
    private struct RowStyle: ButtonStyle {
        func makeBody(configuration: Configuration) -> some View { Row(configuration: configuration) }
        struct Row: View {
            let configuration: Configuration
            @Environment(\.isFocused) private var focused
            var body: some View {
                configuration.label
                    .background(focused ? Theme.surface : .clear, in: RoundedRectangle(cornerRadius: 14))
                    .overlay { if focused { RoundedRectangle(cornerRadius: 14).strokeBorder(Theme.accent, lineWidth: 4) } }
                    .scaleEffect(focused ? 1.015 : 1)
                    .opacity(configuration.isPressed ? 0.6 : 1)
                    .animation(.easeOut(duration: 0.14), value: focused)
            }
        }
    }
}

/// Directed by, written by, studio; then the cast with their photos.
private struct People: View {
    var item: ItemDetail
    @Environment(\.navigate) private var navigate

    var body: some View {
        let credits = Details.credits(item)
        let cast = Array(item.cast.prefix(20))
        if !credits.isEmpty {
            Flow(spacing: Theme.isTV ? 50 : 24) {
                ForEach(credits, id: \.self) { c in
                    VStack(alignment: .leading, spacing: 3) {
                        Text(c.label).foregroundStyle(Theme.quiet).font(Theme.isTV ? .system(size: 21) : .caption)
                        Text(c.names).foregroundStyle(Theme.paper).font(Theme.isTV ? .system(size: 24, weight: .semibold) : .system(size: 14, weight: .semibold))
                    }
                }
            }
            .padding(.horizontal, Theme.edge)
        }
        if !cast.isEmpty {
            CardRow(title: "Cast") {
                ForEach(Array(cast.enumerated()), id: \.offset) { _, c in
                    PersonFace(name: c.name, imageId: c.imageId, line: c.character) {
                        if !c.personId.isEmpty { navigate(.person(c.personId)) }
                    }
                }
            }
        }
    }
}

/// A person, born when, their story, and the titles here they appear in.
struct PersonView: View {
    var id: String
    @Environment(AppModel.self) private var app
    @Environment(\.navigate) private var navigate
    @State private var person: Person?
    @State private var error = ""
    @State private var width: CGFloat = 0
    @State private var open = false

    var body: some View {
        Group {
            if let person {
                ScrollView(.vertical) {
                    VStack(alignment: .leading, spacing: Theme.isTV ? 40 : 20) {
                        header(person).padding(.horizontal, Theme.edge)
                        let grid = LibraryView.grid(width)
                        LazyVGrid(columns: Array(repeating: GridItem(.fixed(grid.card), spacing: Theme.gap, alignment: .top), count: grid.columns),
                                  alignment: .leading, spacing: Theme.isTV ? 50 : 18) {
                            ForEach(person.items) { card in
                                PosterCard(card: card, width: grid.card) { navigate(.item(card.id)) }
                            }
                        }
                        .padding(.horizontal, Theme.edge)
                        if person.items.isEmpty {
                            Text("No titles here yet.").foregroundStyle(Theme.quiet).padding(.horizontal, Theme.edge)
                        }
                    }
                    .padding(.vertical, Theme.isTV ? 30 : 12)
                    .sidebarDoorway()
                }
                .scrollClipDisabled()
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
            } else if !error.isEmpty {
                StatusView(text: error) { Task { await load() } }
            } else {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .task(id: id) { await load() }
    }

    private func header(_ p: Person) -> some View {
        VStack(alignment: .leading, spacing: Theme.isTV ? 20 : 12) {
            HStack(spacing: Theme.isTV ? 36 : 18) {
                let size: CGFloat = Theme.isTV ? 180 : 88
                ZStack {
                    Theme.raised
                    Text(initials(p.name)).font(.system(size: size * 0.32, weight: .bold)).foregroundStyle(Theme.quiet)
                    if p.imageId != nil { Artwork(id: p.imageId, size: size) }
                }
                .frame(width: size, height: size)
                .clipShape(Circle())
                VStack(alignment: .leading, spacing: 6) {
                    Text(p.name)
                        .font(Theme.isTV ? .system(size: 60, weight: .heavy) : .system(size: 28, weight: .heavy))
                        .foregroundStyle(Theme.paper)
                    if let born = Format.bornOn(p.birthday) {
                        Text(born).foregroundStyle(Theme.quiet).font(Theme.isTV ? .system(size: 24) : .subheadline)
                    }
                }
            }
            if let bio = p.biography?.nilIfBlank {
                // A long story shows four lines; on a touch screen a tap shows all of it.
                Text(bio)
                    .font(Theme.isTV ? .system(size: 24) : .system(size: 15))
                    .foregroundStyle(Theme.paperSoft)
                    .lineLimit(open ? nil : 4)
                    .frame(maxWidth: Theme.isTV ? 1300 : .infinity, alignment: .leading)
                    #if os(iOS)
                    .onTapGesture { open.toggle() }
                    #endif
            }
        }
    }

    private func load() async {
        guard let s = app.session else { return }
        do {
            person = try await s.client.person(id)
        } catch is CancellationError {
        } catch {
            app.check(error)
            self.error = "Can't load this person: \(error.localizedDescription)"
        }
    }
}

/// Lays its children out in lines, wrapping when a line is full.
struct Flow: Layout {
    var spacing: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let rows = arrange(subviews, width: proposal.width ?? .infinity)
        let width = rows.map(\.width).max() ?? 0
        let height = rows.reduce(0) { $0 + $1.height } + lineGap * CGFloat(max(0, rows.count - 1))
        return CGSize(width: width, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for row in arrange(subviews, width: bounds.width) {
            var x = bounds.minX
            for i in row.items {
                let size = subviews[i].sizeThatFits(.unspecified)
                subviews[i].place(at: CGPoint(x: x, y: y + (row.height - size.height) / 2), proposal: ProposedViewSize(size))
                x += size.width + spacing
            }
            y += row.height + lineGap
        }
    }

    private var lineGap: CGFloat { spacing * 0.6 }

    private struct Row {
        var items: [Int] = []
        var width: CGFloat = 0
        var height: CGFloat = 0
    }

    private func arrange(_ subviews: Subviews, width: CGFloat) -> [Row] {
        var rows: [Row] = []
        var row = Row()
        for i in subviews.indices {
            let size = subviews[i].sizeThatFits(.unspecified)
            let gap = row.items.isEmpty ? 0 : spacing
            if !row.items.isEmpty, row.width + gap + size.width > width {
                rows.append(row)
                row = Row()
            }
            row.width += (row.items.isEmpty ? 0 : spacing) + size.width
            row.height = max(row.height, size.height)
            row.items.append(i)
        }
        if !row.items.isEmpty { rows.append(row) }
        return rows
    }
}
