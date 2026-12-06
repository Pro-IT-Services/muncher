import SwiftUI
import MuncherKit

/// Each sort with its name, and its name when reversed: one press picks it, the next turns it round.
private let sorts: [(key: String, label: String, reversed: String)] = [
    ("added", "Recently added", "Oldest added"),
    ("title", "A to Z", "Z to A"),
    ("year", "Newest year", "Oldest year"),
    ("rating", "Highest rated", "Lowest rated"),
]

/// A library's titles, a page at a time.
@Observable
final class LibraryModel {
    var cards: [Card] = []
    var total = 0
    var sort = "added"
    var reverse = false
    var error = ""
    var loaded = false
    @ObservationIgnored private var loading = false

    /// Picks a sort; picking the current one again reverses it.
    func sortBy(_ key: String) {
        if key == sort { reverse.toggle() } else { sort = key; reverse = false }
        cards = []; total = 0; loaded = false
    }

    func more(_ client: MuncherClient, libraryId: String) async {
        guard !loading, !loaded || cards.count < total else { return }
        loading = true
        defer { loading = false }
        let (sort, reverse) = (self.sort, self.reverse)
        do {
            let page = try await client.libraryItems(libraryId, sort: sort, offset: cards.count, limit: 100, reverse: reverse)
            guard sort == self.sort, reverse == self.reverse else { return }
            cards += page.items
            total = page.total
            loaded = true
            error = ""
        } catch is CancellationError {
        } catch {
            self.error = "Can't load this library: \(error.localizedDescription)"
        }
    }
}

/// A library as a poster grid, with sorts and a search box; while searching, the grid shows
/// the library's matches, best first, and choosing a sort ends the search.
struct LibraryView: View {
    var library: Library
    @Environment(AppModel.self) private var app
    @Environment(\.navigate) private var navigate
    @State private var model = LibraryModel()
    @State private var query = ""
    @State private var found: [Card]?
    @State private var width: CGFloat = 0

    var body: some View {
        let searching = !query.trimmingCharacters(in: .whitespaces).isEmpty
        let shown = searching ? (found ?? []) : model.cards
        ScrollView(.vertical) {
            VStack(alignment: .leading, spacing: Theme.isTV ? 30 : 14) {
                sortRow(searching: searching)
                Text(caption(searching: searching, count: shown.count))
                    .font(Theme.isTV ? .system(size: 22) : .system(size: 13))
                    .foregroundStyle(Theme.quiet)
                    .padding(.horizontal, Theme.edge)
                let grid = Self.grid(width)
                LazyVGrid(columns: Array(repeating: GridItem(.fixed(grid.card), spacing: Theme.gap, alignment: .top), count: grid.columns),
                          alignment: .leading, spacing: Theme.isTV ? 50 : 18) {
                    ForEach(shown) { card in
                        PosterCard(card: card, width: grid.card) { navigate(.item(card.id)) }
                            .onAppear {
                                if !searching, card.id == model.cards.last?.id { Task { await more() } }
                            }
                    }
                }
                .padding(.horizontal, Theme.edge)
                if !model.error.isEmpty && !searching {
                    StatusView(text: model.error) { Task { await more() } }
                }
            }
            .padding(.vertical, Theme.isTV ? 20 : 8)
            .sidebarDoorway()
        }
        .scrollClipDisabled()
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
        .navigationTitle(library.name)
        #if os(iOS)
        // A TV's search keyboard would fill the page; there a button in the sorts opens a search page.
        .searchable(text: $query, prompt: "Search \(library.name)")
        .task(id: query) { await search() }
        #endif
        .task(id: "\(model.sort)\(model.reverse)") { if model.cards.isEmpty { await more() } }
    }

    /// As many posters of about the usual width as fit (at least three), stretched to fill the row.
    static func grid(_ width: CGFloat) -> (columns: Int, card: CGFloat) {
        let room = max(0, width - 2 * Theme.edge)
        guard room > 0 else { return (3, Theme.posterWidth) }
        let n = max(3, Int((room + Theme.gap) / (Theme.posterWidth + Theme.gap)))
        return (n, ((room - CGFloat(n - 1) * Theme.gap) / CGFloat(n)).rounded(.down))
    }

    private func more() async {
        guard let s = app.session else { return }
        await model.more(s.client, libraryId: library.id)
    }

    private func search() async {
        let q = query.trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty, let s = app.session else { found = nil; return }
        try? await Task.sleep(for: .milliseconds(300))
        guard !Task.isCancelled else { return }
        if let r = try? await s.client.search(q, libraryId: library.id) { found = r.items }
    }

    private func caption(searching: Bool, count: Int) -> String {
        if searching { return found == nil ? "Searching…" : count == 1 ? "1 match" : "\(count) matches" }
        if !model.loaded { return "" }
        return model.total == 1 ? "1 title" : "\(model.total) titles"
    }

    private func sortRow(searching: Bool) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: Theme.isTV ? 20 : 8) {
                #if os(tvOS)
                Button { navigate(.search(library)) } label: {
                    Label("Search", systemImage: "magnifyingglass")
                }
                .buttonStyle(PillStyle())
                #endif
                ForEach(sorts, id: \.key) { s in
                    let on = s.key == model.sort && !searching
                    Button {
                        if searching {
                            query = ""
                            if s.key != model.sort { model.sortBy(s.key) }
                        } else {
                            model.sortBy(s.key)
                        }
                    } label: {
                        HStack(spacing: 8) {
                            Text(on && model.reverse ? s.reversed : s.label)
                            if on { Image(systemName: model.reverse ? "arrow.up" : "arrow.down") }
                        }
                    }
                    .buttonStyle(PillStyle(prominent: on))
                }
            }
            .padding(.horizontal, Theme.edge)
            .padding(.vertical, Theme.isTV ? 14 : 0)
        }
        .scrollClipDisabled()
        #if os(tvOS)
        .focusSection()
        #endif
    }
}
