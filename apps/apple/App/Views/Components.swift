import SwiftUI
import MuncherKit

// The building blocks every screen uses. On a TV, focus lifts a card and rings it in the accent
// colour, and buttons take that colour (the same look as the Android TV and Samsung apps); on a
// touch screen they are plain and react to a press.

/// Artwork that lifts and gets an accent ring when focused (TV), or dims while pressed (touch).
struct TileStyle: ButtonStyle {
    var corner: CGFloat = 10
    var circle = false

    func makeBody(configuration: Configuration) -> some View {
        Tile(configuration: configuration, corner: corner, circle: circle)
    }

    private struct Tile: View {
        let configuration: Configuration
        let corner: CGFloat
        let circle: Bool
        @Environment(\.isFocused) private var focused

        var body: some View {
            configuration.label
                #if os(tvOS)
                .scaleEffect(focused ? 1.07 : 1, anchor: .center)
                .shadow(color: .black.opacity(focused ? 0.6 : 0), radius: 24, y: 18)
                .animation(.easeOut(duration: 0.16), value: focused)
                #else
                .opacity(configuration.isPressed ? 0.6 : 1)
                #endif
        }
    }
}

/// The accent ring a focused tile's artwork gets (TV only).
private struct FocusRing: ViewModifier {
    var corner: CGFloat
    var circle: Bool
    @Environment(\.isFocused) private var focused

    func body(content: Content) -> some View {
        #if os(tvOS)
        content.overlay {
            if focused {
                if circle { Circle().strokeBorder(Theme.accent, lineWidth: 5) } else { RoundedRectangle(cornerRadius: corner).strokeBorder(Theme.accent, lineWidth: 5) }
            }
        }
        #else
        content
        #endif
    }
}

extension View {
    func focusRing(corner: CGFloat = 10, circle: Bool = false) -> some View { modifier(FocusRing(corner: corner, circle: circle)) }
}

/// The accent colour when focused (TV) or for the main action, a light wash otherwise.
struct PillStyle: ButtonStyle {
    var prominent = false

    func makeBody(configuration: Configuration) -> some View {
        Pill(configuration: configuration, prominent: prominent)
    }

    private struct Pill: View {
        let configuration: Configuration
        let prominent: Bool
        @Environment(\.isFocused) private var focused

        var body: some View {
            let on = Theme.isTV ? focused : prominent
            configuration.label
                .font(Theme.isTV ? .system(size: 28, weight: .bold) : .system(size: 16, weight: .semibold))
                .padding(.horizontal, Theme.isTV ? 34 : 18)
                .padding(.vertical, Theme.isTV ? 16 : 11)
                // On a TV the chosen one (a sort, say) keeps accent text while focus is elsewhere.
                .foregroundStyle(on ? Theme.ink : prominent ? Theme.accent : Theme.paper)
                .background(on ? Theme.accent : Theme.paper.opacity(prominent ? 0.2 : 0.12), in: Capsule())
                .scaleEffect(Theme.isTV && focused ? 1.05 : 1)
                .opacity(configuration.isPressed ? 0.7 : 1)
                .animation(.easeOut(duration: 0.14), value: focused)
        }
    }
}

/// A thin accent bar showing how far through a title is.
struct ProgressLine: View {
    var value: Double

    var body: some View {
        if value > 0 {
            GeometryReader { g in
                ZStack(alignment: .leading) {
                    Rectangle().fill(.black.opacity(0.55))
                    Rectangle().fill(Theme.accent).frame(width: g.size.width * min(1, value))
                }
            }
            .frame(height: Theme.isTV ? 6 : 4)
        }
    }
}

/// A poster with its name and a short line under it ("S2 E4, 23 min left", "2024").
struct PosterCard: View {
    var card: Card
    var width: CGFloat = Theme.posterWidth
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: Theme.isTV ? 14 : 6) {
                art
                VStack(alignment: .leading, spacing: 2) {
                    Text(card.kind == "episode" ? (card.showTitle ?? card.title) : card.title)
                        .font(Theme.isTV ? .system(size: 24, weight: .semibold) : .system(size: 13, weight: .semibold))
                        .foregroundStyle(Theme.paperSoft)
                    let line = Format.cardLine(card)
                    if !line.isEmpty {
                        Text(line).font(Theme.isTV ? .system(size: 21) : .system(size: 12)).foregroundStyle(Theme.quiet)
                    }
                }
                .lineLimit(1)
                .frame(width: width, alignment: .leading)
            }
        }
        .buttonStyle(TileStyle())
        .accessibilityLabel(card.title)
    }

    private var art: some View {
        Artwork(id: card.posterId ?? card.backdropId, size: width * 1.5)
            .frame(width: width, height: width * 1.5)
            .spoilerBlur(card.spoiler)
            .overlay(alignment: .bottom) { ProgressLine(value: Format.progress(card)) }
            .overlay(alignment: .topTrailing) { Corner(card: card) }
            .clipShape(RoundedRectangle(cornerRadius: 10))
            .focusRing()
    }
}

/// A wide still (Continue watching, episodes) with the title over a dark fade. Next up cards
/// say so; a spoiler's picture is blurred (the show's backdrop when the still was held back).
struct WideCard: View {
    var card: Card
    var width: CGFloat = Theme.wideWidth
    var action: () -> Void
    @Environment(AppModel.self) private var app

    var body: some View {
        let showArt = card.spoiler ? app.session?.summaries[card.showId]?.backdropId : nil
        Button(action: action) {
            VStack(alignment: .leading, spacing: Theme.isTV ? 14 : 6) {
                Artwork(id: card.backdropId ?? showArt ?? card.posterId, size: width)
                    .frame(width: width, height: width * 9 / 16)
                    .spoilerBlur(card.spoiler)
                    .overlay(alignment: .topLeading) { if card.nextUp { NextUpBadge() } }
                    .overlay(alignment: .bottom) { ProgressLine(value: Format.progress(card)) }
                    .clipShape(RoundedRectangle(cornerRadius: 10))
                    .focusRing()
                VStack(alignment: .leading, spacing: 2) {
                    Text(card.showTitle ?? card.title)
                        .font(Theme.isTV ? .system(size: 24, weight: .semibold) : .system(size: 13, weight: .semibold))
                        .foregroundStyle(Theme.paperSoft)
                    let line = [card.kind == "episode" ? card.title : nil, Format.cardLine(card).nilIfBlank].compactMap { $0 }.joined(separator: " · ")
                    if !line.isEmpty {
                        Text(line).font(Theme.isTV ? .system(size: 21) : .system(size: 12)).foregroundStyle(Theme.quiet)
                    }
                }
                .lineLimit(1)
                .frame(width: width, alignment: .leading)
            }
        }
        .buttonStyle(TileStyle())
        .accessibilityLabel(card.title)
    }
}

/// The small "Next up" label on a Continue watching card that is a show's next episode.
struct NextUpBadge: View {
    var body: some View {
        Text("Next up")
            .font(Theme.isTV ? .system(size: 20, weight: .bold) : .system(size: 11, weight: .bold))
            .foregroundStyle(Theme.ink)
            .padding(.horizontal, Theme.isTV ? 12 : 7)
            .padding(.vertical, Theme.isTV ? 5 : 3)
            .background(Theme.accent, in: Capsule())
            .padding(Theme.isTV ? 12 : 6)
    }
}

extension View {
    /// A strong blur over a spoiler's picture (an unwatched episode, for people who hide spoilers).
    @ViewBuilder func spoilerBlur(_ on: Bool) -> some View {
        if on {
            blur(radius: Theme.isTV ? 36 : 18, opaque: true).clipped()
        } else {
            self
        }
    }
}

/// A watchlist title still waiting for the library: its poster from the web (no sign-in
/// needed), its name and "Waiting for the library". Choosing it does nothing.
struct WaitingCard: View {
    var entry: WatchlistEntry
    var width: CGFloat = Theme.posterWidth

    var body: some View {
        Button {} label: {
            VStack(alignment: .leading, spacing: Theme.isTV ? 14 : 6) {
                ZStack {
                    Theme.raised
                    Text(initials(entry.title)).font(.system(size: width * 0.22, weight: .bold)).foregroundStyle(Theme.quiet)
                    AsyncImage(url: entry.posterUrl.flatMap(URL.init(string:))) { image in
                        image.resizable().aspectRatio(contentMode: .fill)
                    } placeholder: {
                        Color.clear
                    }
                }
                .frame(width: width, height: width * 1.5)
                .clipShape(RoundedRectangle(cornerRadius: 10))
                .opacity(0.75)
                .focusRing()
                VStack(alignment: .leading, spacing: 2) {
                    Text(entry.title)
                        .font(Theme.isTV ? .system(size: 24, weight: .semibold) : .system(size: 13, weight: .semibold))
                        .foregroundStyle(Theme.paperSoft)
                    Text("Waiting for the library")
                        .font(Theme.isTV ? .system(size: 21) : .system(size: 12))
                        .foregroundStyle(Theme.quiet)
                }
                .lineLimit(1)
                .frame(width: width, alignment: .leading)
            }
        }
        .buttonStyle(TileStyle())
        .accessibilityLabel("\(entry.title), waiting for the library")
    }
}

/// Played tick, or how many episodes are left to watch.
private struct Corner: View {
    var card: Card

    var body: some View {
        let size: CGFloat = Theme.isTV ? 34 : 22
        if card.played {
            Image(systemName: "checkmark")
                .font(.system(size: size * 0.5, weight: .heavy))
                .foregroundStyle(Theme.ink)
                .frame(width: size, height: size)
                .background(Theme.accent, in: Circle())
                .padding(6)
        } else if let n = card.unplayedCount, n > 0, card.kind == "show" || card.kind == "season" {
            Text("\(n)")
                .font(.system(size: size * 0.5, weight: .heavy))
                .foregroundStyle(Theme.ink)
                .frame(minWidth: size, minHeight: size)
                .padding(.horizontal, 4)
                .background(Theme.accent, in: Capsule())
                .padding(6)
        }
    }
}

/// A person's photo in a circle (or their initials), with their name and a line under it.
struct PersonFace: View {
    var name: String
    var imageId: String?
    var line: String = ""
    var action: () -> Void

    var body: some View {
        let size = Theme.faceSize
        Button(action: action) {
            VStack(spacing: Theme.isTV ? 12 : 6) {
                ZStack {
                    Theme.raised
                    Text(initials(name)).font(.system(size: size * 0.32, weight: .bold)).foregroundStyle(Theme.quiet)
                    if imageId != nil { Artwork(id: imageId, size: size) }
                }
                .frame(width: size, height: size)
                .clipShape(Circle())
                .focusRing(circle: true)
                VStack(spacing: 2) {
                    Text(name).font(Theme.isTV ? .system(size: 22, weight: .semibold) : .system(size: 12, weight: .semibold)).foregroundStyle(Theme.paperSoft)
                    if !line.isEmpty { Text(line).font(Theme.isTV ? .system(size: 19) : .system(size: 11)).foregroundStyle(Theme.quiet) }
                }
                .lineLimit(1)
                .frame(width: size + (Theme.isTV ? 40 : 16))
            }
        }
        .buttonStyle(TileStyle())
    }
}

/// "AB" from "Ann Brown".
func initials(_ name: String) -> String {
    name.split(separator: " ").prefix(2).compactMap { $0.first.map(String.init) }.joined().uppercased()
}

/// A row heading and a sideways list of cards.
struct CardRow<Content: View>: View {
    var title: String
    @ViewBuilder var content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.isTV ? 20 : 10) {
            Text(title)
                .font(Theme.isTV ? .system(size: 32, weight: .bold) : .system(size: 18, weight: .bold))
                .foregroundStyle(Theme.paper)
                .padding(.horizontal, Theme.edge)
            ScrollView(.horizontal, showsIndicators: false) {
                LazyHStack(alignment: .top, spacing: Theme.gap) { content() }
                    .padding(.horizontal, Theme.edge)
                    .padding(.vertical, Theme.isTV ? 24 : 0)
            }
            .scrollClipDisabled()
        }
        #if os(tvOS)
        .focusSection()
        #endif
    }
}

/// A full-screen message: loading, an error with Try again, or nothing found.
struct StatusView: View {
    var text: String
    var retry: (() -> Void)?

    var body: some View {
        VStack(spacing: 24) {
            Text(text).font(Theme.isTV ? .title3 : .body).foregroundStyle(Theme.quiet).multilineTextAlignment(.center)
            if let retry { Button("Try again", action: retry).buttonStyle(PillStyle(prominent: true)) }
        }
        .padding(Theme.edge)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

extension String {
    var nilIfBlank: String? { trimmingCharacters(in: .whitespaces).isEmpty ? nil : self }
}

extension View {
    /// Muncher's dark ground behind a page (a phone's navigation stack is black otherwise).
    @ViewBuilder func groundBackground() -> some View {
        #if os(iOS)
        containerBackground(Theme.ground, for: .navigation)
        #else
        background(Theme.ground)
        #endif
    }
}

/// Opens a page in the navigation stack the view is in.
struct NavigateAction: Sendable {
    let go: @MainActor @Sendable (Route) -> Void
    @MainActor func callAsFunction(_ route: Route) { go(route) }
}

extension EnvironmentValues {
    @Entry var navigate = NavigateAction { _ in }
}

/// A tab's navigation stack: the pages a card or a person opens, and links from outside
/// (muncher://item/ID) when `takesLinks` is set.
struct RouteStack<Root: View>: View {
    var takesLinks = false
    @ViewBuilder var root: () -> Root
    @Environment(AppModel.self) private var app
    @State private var path = NavigationPath()

    var body: some View {
        NavigationStack(path: $path) {
            root()
                .groundBackground()
                .navigationDestination(for: Route.self) { route in
                    Group {
                        switch route {
                        case .item(let id): ItemView(id: id)
                        case .person(let id): PersonView(id: id)
                        case .library(let library): LibraryView(library: library)
                        case .search(let library): SearchView(library: library)
                        }
                    }
                    .groundBackground()
                }
        }
        .environment(\.navigate, NavigateAction { [path = $path] in path.wrappedValue.append($0) })
        .onChange(of: app.pendingRoute, initial: true) { _, route in
            guard takesLinks, let route else { return }
            app.pendingRoute = nil
            path.append(route)
        }
    }
}

extension View {
    /// Up from the top of this page reaches the sidebar (Apple TV), as left from the first
    /// column does. Put it on the page's scrolling content, not on a page whose top is a search
    /// field.
    @ViewBuilder func sidebarDoorway() -> some View {
        #if os(tvOS)
        overlay(alignment: .top) { SidebarDoorway().frame(height: 1) }
        #else
        self
        #endif
    }
}

#if os(tvOS)
/// On Apple TV the sidebar's button sits above the page, but the remote reaches it only with
/// left or Back. This invisible strip at the top of a page's scrolling content sends an up press
/// from the first row there too. It scrolls with the content, so further down up still moves
/// between rows.
struct SidebarDoorway: UIViewRepresentable {
    func makeUIView(context: Context) -> Doorway { Doorway() }
    func updateUIView(_ view: Doorway, context: Context) {}

    final class Doorway: UIView {
        private let guide = UIFocusGuide()
        private weak var sidebar: UIView?
        private var observer: NSObjectProtocol?

        override init(frame: CGRect) {
            super.init(frame: frame)
            addLayoutGuide(guide)
            NSLayoutConstraint.activate([
                guide.leadingAnchor.constraint(equalTo: leadingAnchor),
                guide.trailingAnchor.constraint(equalTo: trailingAnchor),
                guide.topAnchor.constraint(equalTo: topAnchor),
                guide.bottomAnchor.constraint(equalTo: bottomAnchor),
            ])
        }

        required init?(coder: NSCoder) { fatalError() }

        // Leaving the window (which comes before going away) stops the watching.
        override func didMoveToWindow() {
            super.didMoveToWindow()
            if let observer { NotificationCenter.default.removeObserver(observer) }
            observer = nil
            guard window != nil else { return }
            aim()
            // The sidebar may be made after this page, or made again; look again when focus moves.
            observer = NotificationCenter.default.addObserver(forName: UIFocusSystem.didUpdateNotification, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.aim() }
            }
        }

        private func aim() {
            if sidebar?.window == nil, let w = window { sidebar = Self.findSidebar(in: w, window: w) }
            guide.preferredFocusEnvironments = sidebar.map { [$0] } ?? []
        }

        /// SwiftUI draws the sidebar as a list down the left edge of the screen.
        private static func findSidebar(in view: UIView, window: UIWindow) -> UIView? {
            if let list = view as? UICollectionView {
                let f = list.convert(list.bounds, to: window)
                if f.minX <= 1, f.width < window.bounds.width / 3, f.height > window.bounds.height * 0.8 { return list }
            }
            for child in view.subviews {
                if let found = findSidebar(in: child, window: window) { return found }
            }
            return nil
        }
    }
}
#endif
