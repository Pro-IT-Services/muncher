import SwiftUI
import MuncherKit

struct HomeRow: Identifiable {
    var title: String
    var cards: [Card]
    var wide = false
    /// The watchlist row: its entries, some of them still waiting for the library.
    var entries: [WatchlistEntry]?
    var id: String { title }

    static let continueWatching = "Continue watching"
    static let watchlist = "Your watchlist"
}

/// Home's rows: Continue watching, the watchlist, then what was added to each library.
@Observable
final class HomeModel {
    var rows: [HomeRow]?
    var error = ""
    /// The card just hidden from Continue Watching, while its Undo is offered.
    private(set) var hidden: Card?
    @ObservationIgnored private var hiddenGeneration = 0

    func load(_ session: Session, app: AppModel) async {
        do {
            let c = session.client
            async let home = c.home()
            async let watchlist = try? c.watchlist()
            let libraries = session.libraries.isEmpty ? try await c.libraries().filter(\.isVideo) : session.libraries
            var added = [HomeRow?](repeating: nil, count: libraries.count)
            try await withThrowingTaskGroup(of: (Int, HomeRow).self) { group in
                for (i, lib) in libraries.enumerated() {
                    group.addTask { (i, HomeRow(title: "Recently added in \(lib.name)", cards: try await c.libraryItems(lib.id, sort: "added", limit: 20).items)) }
                }
                for try await (i, row) in group { added[i] = row }
            }
            let cw = try await home.continueWatching
            let wanted = Array((await watchlist ?? []).prefix(20))
            rows = (cw.isEmpty ? [] : [HomeRow(title: HomeRow.continueWatching, cards: cw, wide: true)])
                + (wanted.isEmpty ? [] : [HomeRow(title: HomeRow.watchlist, cards: wanted.compactMap(\.card), entries: wanted)])
                + added.compactMap { $0 }.filter { !$0.cards.isEmpty }
            error = ""
            await session.summaries.load(rows!.flatMap { $0.cards.map { $0.showId ?? $0.id } })
        } catch is CancellationError {
        } catch {
            app.check(error)
            if rows == nil { self.error = "Can't load Home: \(error.localizedDescription)" }
        }
    }

    /// What hiding a card acts on: an episode stands for its show.
    private static func target(_ card: Card) -> String {
        card.kind == "episode" ? card.showId ?? card.id : card.id
    }

    /// Hides a card's title from Continue Watching (progress is kept), with Undo for 8 seconds.
    func hide(_ card: Card, _ session: Session, app: AppModel) async {
        do {
            try await session.client.setContinueHidden(Self.target(card), true)
        } catch {
            app.check(error)
            return
        }
        if let i = rows?.firstIndex(where: { $0.title == HomeRow.continueWatching }) {
            rows![i].cards.removeAll { $0.id == card.id }
            if rows![i].cards.isEmpty { rows!.remove(at: i) }
        }
        hiddenGeneration += 1
        let gen = hiddenGeneration
        hidden = card
        Task {
            try? await Task.sleep(for: .seconds(8))
            if gen == hiddenGeneration { hidden = nil }
        }
    }

    /// Shows the hidden title in Continue Watching again.
    func undoHide(_ session: Session, app: AppModel) async {
        guard let card = hidden else { return }
        hiddenGeneration += 1
        hidden = nil
        do {
            try await session.client.setContinueHidden(Self.target(card), false)
        } catch {
            app.check(error)
        }
        await load(session, app: app)
    }
}

struct HomeView: View {
    @Environment(AppModel.self) private var app
    @Environment(\.navigate) private var navigate
    @State private var model = HomeModel()
    /// The card the hero describes: the focused one on a TV, the first one on a phone.
    @State private var featured: Card?
    /// "row title/card id" of the focused card (TV).
    @FocusState private var focus: String?

    var body: some View {
        Group {
            if let rows = model.rows {
                if rows.isEmpty {
                    StatusView(text: "Nothing here yet. Add a library on the server's web page.")
                } else {
                    content(rows)
                }
            } else if !model.error.isEmpty {
                StatusView(text: model.error) { Task { await reload() } }
            } else {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        #if os(iOS)
        .navigationTitle("Home")
        .toolbar(.hidden, for: .navigationBar)
        #endif
        // Again on every return, so progress and Continue watching are current.
        .onAppear { Task { await reload() } }
        .onChange(of: app.session?.progressSaved) { Task { await reload() } }
    }

    private func hide(_ card: Card) async {
        guard let s = app.session else { return }
        // Focus moves to the card on the right, else the left, once this one has gone.
        let row = model.rows?.first { $0.title == HomeRow.continueWatching }?.cards ?? []
        let next = row.firstIndex { $0.id == card.id }.flatMap { i in
            i + 1 < row.count ? row[i + 1] : (i > 0 ? row[i - 1] : nil)
        }
        // Focus first moves to the neighbour, then the card goes: a focused card that disappears
        // (with the context menu still closing) leaves nothing focused on tvOS.
        try? await Task.sleep(for: .milliseconds(900))
        if let next { focus = "\(HomeRow.continueWatching)/\(next.id)" }
        try? await Task.sleep(for: .milliseconds(100))
        await model.hide(card, s, app: app)
        let cards = model.rows?.flatMap(\.cards) ?? []
        if featured?.id == card.id { featured = cards.first }
    }

    private func undo() async {
        guard let s = app.session, let card = model.hidden else { return }
        await model.undoHide(s, app: app)
        // The card is back: focus goes to it.
        try? await Task.sleep(for: .milliseconds(300))
        focus = "\(HomeRow.continueWatching)/\(card.id)"
    }

    private func reload() async {
        guard let s = app.session else { return }
        await model.load(s, app: app)
        // The same title again with its new progress, else the first.
        let cards = model.rows?.flatMap(\.cards) ?? []
        featured = featured.flatMap { f in cards.first { $0.id == f.id } } ?? cards.first
    }

    private func content(_ rows: [HomeRow]) -> some View {
        ZStack(alignment: .topTrailing) {
            #if os(tvOS)
            Backdrop(card: featured)
            #endif
            list(rows)
        }
    }

    private func list(_ rows: [HomeRow]) -> some View {
        ScrollView(.vertical) {
            VStack(alignment: .leading, spacing: Theme.rowSpacing) {
                if let featured { Hero(card: featured) }
                if let hidden = model.hidden { HiddenNotice(card: hidden) { Task { await undo() } } }
                ForEach(rows) { row in
                    CardRow(title: row.title) {
                        if let entries = row.entries {
                            ForEach(entries) { entry in
                                if let card = entry.card {
                                    tile(card, wide: false).focused($focus, equals: "\(row.title)/\(card.id)")
                                } else {
                                    WaitingCard(entry: entry).focused($focus, equals: "\(row.title)/\(entry.id)")
                                }
                            }
                        } else {
                            ForEach(row.cards) { card in
                                tile(card, wide: row.wide).focused($focus, equals: "\(row.title)/\(card.id)")
                            }
                        }
                    }
                }
            }
            .padding(.bottom, Theme.edge)
            .sidebarDoorway()
        }
        #if os(tvOS)
        .onChange(of: focus) { _, key in
            guard let key, let slash = key.firstIndex(of: "/") else { return }
            let row = rows.first { $0.title == key[..<slash] }
            if let card = row?.cards.first(where: { $0.id == key[key.index(after: slash)...] }) { featured = card }
        }
        #endif
        .scrollClipDisabled()
    }

    @ViewBuilder
    private func tile(_ card: Card, wide: Bool) -> some View {
        if wide {
            // Continue watching plays on from where it stopped. A long press (holding Select on
            // the remote) offers hiding it.
            WideCard(card: card) { app.play(card.id, from: card.positionMs) }
                .contextMenu {
                    Button("Hide from Continue Watching", systemImage: "eye.slash") {
                        Task { await hide(card) }
                    }
                }
        } else {
            PosterCard(card: card) { navigate(.item(card.id)) }
        }
    }
}

/// "{title} is hidden from Continue Watching. Your progress is kept." with Undo (an episode
/// names its show).
private struct HiddenNotice: View {
    var card: Card
    var undo: () -> Void

    var body: some View {
        let name = card.kind == "episode" ? card.showTitle ?? card.title : card.title
        HStack(spacing: Theme.isTV ? 30 : 12) {
            Text("\(name) is hidden from Continue Watching. Your progress is kept.")
                .font(Theme.isTV ? .system(size: 26) : .system(size: 14))
                .foregroundStyle(Theme.paper)
                .lineLimit(2)
            Button("Undo", action: undo).buttonStyle(PillStyle(prominent: true))
        }
        .padding(.horizontal, Theme.isTV ? 30 : 14)
        .padding(.vertical, Theme.isTV ? 18 : 10)
        .background(Theme.surface.opacity(0.95), in: RoundedRectangle(cornerRadius: Theme.isTV ? 18 : 12))
        .padding(.horizontal, Theme.edge)
        #if os(tvOS)
        .focusSection()
        #endif
        .transition(.opacity)
    }
}

/// The featured title's logo (or name), tagline and facts; on a phone over its backdrop.
private struct Hero: View {
    @Environment(AppModel.self) private var app
    @Environment(\.navigate) private var navigate
    var card: Card

    var body: some View {
        let d = app.session?.summaries[card.showId ?? card.id]
        #if os(tvOS)
        info(d)
            .frame(width: 820, alignment: .leading)
            .frame(height: 420, alignment: .bottomLeading)
            .padding(.horizontal, Theme.edge)
            .animation(.easeOut(duration: 0.2), value: card.id)
        #else
        Button { navigate(.item(card.showId ?? card.id)) } label: {
            ZStack(alignment: .bottomLeading) {
                Artwork(id: card.backdropId ?? card.posterId, size: 900)
                    .frame(height: 300)
                    .frame(maxWidth: .infinity)
                    .clipped()
                LinearGradient(colors: [.clear, Theme.ground.opacity(0.6), Theme.ground], startPoint: .top, endPoint: .bottom)
                info(d).padding(Theme.edge)
            }
        }
        .buttonStyle(.plain)
        #endif
    }

    private func info(_ d: ItemDetail?) -> some View {
        VStack(alignment: .leading, spacing: Theme.isTV ? 16 : 8) {
            Logo(card: card, detail: d)
            if let d, card.kind != "episode", !d.tagline.isEmpty {
                Text(d.tagline).italic().foregroundStyle(Theme.paper).lineLimit(2)
                    .font(Theme.isTV ? .system(size: 28) : .system(size: 15))
            }
            Text(heroLine(d)).foregroundStyle(Theme.paperSoft).lineLimit(1)
                .font(Theme.isTV ? .system(size: 24, weight: .medium) : .system(size: 13, weight: .medium))
        }
    }

    private func heroLine(_ d: ItemDetail?) -> String {
        let score = d.flatMap { Details.scores($0).first }
        return [
            card.kind == "episode" ? card.title : nil,
            Format.episodeCode(card),
            card.year.map(String.init),
            d.flatMap { card.kind == "episode" ? nil : Details.genres($0, max: 2).joined(separator: ", ").nilIfBlank },
            card.positionMs == 0 ? card.runtimeMs.map(Format.duration) : nil,
            Format.timeLeft(card),
            score.map { "\($0.source) \($0.value)" },
        ].compactMap { $0 }.joined(separator: "    ")
    }
}

/// A title's logo, or its name when it has none (or it can't be loaded).
struct Logo: View {
    var card: Card?
    var name: String = ""
    var detail: ItemDetail?
    @State private var failed: String?

    var body: some View {
        let text = card.map { $0.showTitle ?? $0.title } ?? name
        if let id = detail?.logoId, failed != id {
            Artwork(id: id, size: Theme.isTV ? 560 : 300, contentMode: .fit, alignment: .bottomLeading) { ok in if !ok { failed = id } }
                .frame(width: Theme.isTV ? 560 : 260, height: Theme.isTV ? 170 : 90)
                .accessibilityLabel(text)
        } else {
            Text(text)
                .font(Theme.isTV ? .system(size: 72, weight: .heavy) : .system(size: 34, weight: .heavy))
                .foregroundStyle(Theme.paper)
                .lineLimit(2)
                .minimumScaleFactor(0.6)
        }
    }
}

/// The focused title's backdrop behind Home's top half, fading into the page (TV).
struct Backdrop: View {
    var card: Card?
    var id: String? { card?.backdropId ?? card?.posterId }

    var body: some View {
        Artwork(id: id, size: 1920)
            .frame(width: 1300, height: 730)
            .overlay {
                LinearGradient(colors: [Theme.ground, Theme.ground.opacity(0.5), .clear], startPoint: .leading, endPoint: .init(x: 0.6, y: 0.5))
            }
            .overlay {
                LinearGradient(colors: [.clear, Theme.ground.opacity(0.7), Theme.ground], startPoint: .init(x: 0.5, y: 0.45), endPoint: .bottom)
            }
            .animation(.easeOut(duration: 0.3), value: id)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topTrailing)
            .ignoresSafeArea()
    }
}
