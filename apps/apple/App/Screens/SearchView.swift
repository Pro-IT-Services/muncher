import SwiftUI
import MuncherKit

/// Searching everywhere (movies and shows, episodes, and people) or in one library, as you type.
struct SearchView: View {
    var library: Library?
    @Environment(AppModel.self) private var app
    @Environment(\.navigate) private var navigate
    @State private var query = ""
    @State private var result: SearchResult?
    @State private var error = ""

    var body: some View {
        let watchable = (result?.items ?? []).filter { ["movie", "show", "season"].contains($0.kind) }
        let episodes = (result?.items ?? []).filter { $0.kind == "episode" }
        let people = result?.people ?? []
        ScrollView(.vertical) {
            VStack(alignment: .leading, spacing: Theme.rowSpacing) {
                if !watchable.isEmpty {
                    CardRow(title: library?.name ?? "Movies and shows") {
                        ForEach(watchable) { card in PosterCard(card: card) { navigate(.item(card.id)) } }
                    }
                }
                if !episodes.isEmpty {
                    CardRow(title: "Episodes") {
                        ForEach(episodes) { card in WideCard(card: card) { navigate(.item(card.id)) } }
                    }
                }
                if !people.isEmpty {
                    CardRow(title: "People") {
                        ForEach(people) { p in
                            PersonFace(name: p.name, imageId: p.imageId, line: p.credits == 1 ? "1 title" : "\(p.credits) titles") { navigate(.person(p.id)) }
                        }
                    }
                }
                if let result, result.items.isEmpty, result.people.isEmpty {
                    StatusView(text: "Nothing here matches “\(query)”.")
                }
                if !error.isEmpty { StatusView(text: error) }
            }
            .padding(.vertical, Theme.isTV ? 20 : 8)
        }
        .scrollClipDisabled()
        .navigationTitle(library.map { "Search \($0.name)" } ?? "Search")
        .searchable(text: $query, prompt: library.map { "Search \($0.name)" } ?? "Movies, shows, episodes and people")
        .task(id: query) { await search() }
        #if DEBUG
        .onAppear { if query.isEmpty, let q = ProcessInfo.processInfo.environment["MUNCHER_QUERY"] { query = q } }
        #endif
    }

    private func search() async {
        let q = query.trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty, let s = app.session else { result = nil; error = ""; return }
        try? await Task.sleep(for: .milliseconds(300))
        guard !Task.isCancelled else { return }
        do {
            result = try await s.client.search(q, libraryId: library?.id)
            error = ""
        } catch is CancellationError {
        } catch {
            app.check(error)
            self.error = "Can't search: \(error.localizedDescription)"
        }
    }
}
