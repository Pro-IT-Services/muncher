import SwiftUI
import MuncherKit

enum TabKey: Hashable {
    case home, search, libraries, account
    case library(String)
}

/// The app's sections. A TV lists each library in the sidebar; a phone keeps four tabs and
/// lists the libraries under one of them (an iPad shows them as a sidebar too).
struct MainTabs: View {
    @Environment(AppModel.self) private var app
    @State private var tab: TabKey = .home
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var sizeClass
    #endif

    var body: some View {
        let libraries = app.session?.libraries ?? []
        TabView(selection: $tab) {
            Tab("Home", systemImage: "house", value: TabKey.home) {
                RouteStack(takesLinks: true) { HomeView() }
            }
            Tab(value: TabKey.search, role: .search) {
                RouteStack { SearchView() }
            }
            #if os(tvOS)
            TabSection("Libraries") {
                ForEach(libraries) { library in
                    Tab(library.name, systemImage: library.symbol, value: TabKey.library(library.id)) {
                        RouteStack { LibraryView(library: library) }
                    }
                }
            }
            #else
            if sizeClass == .compact {
                Tab("Libraries", systemImage: "rectangle.stack", value: TabKey.libraries) {
                    RouteStack { LibrariesView() }
                }
            } else {
                TabSection("Libraries") {
                    ForEach(libraries) { library in
                        Tab(library.name, systemImage: library.symbol, value: TabKey.library(library.id)) {
                            RouteStack { LibraryView(library: library) }
                        }
                    }
                }
            }
            #endif
            Tab("Account", systemImage: "person.crop.circle", value: TabKey.account) {
                AccountView()
            }
        }
        .tabViewStyle(.sidebarAdaptable)
        .onChange(of: app.pendingRoute) { _, route in
            if route != nil { tab = .home }
        }
        #if DEBUG
        // Test runs can start on another tab: MUNCHER_TAB=search, account, libraries or library:N.
        .onChange(of: libraries.count, initial: true) {
            let want = ProcessInfo.processInfo.environment["MUNCHER_TAB"] ?? ""
            switch want {
            case "search": tab = .search
            case "account": tab = .account
            case "libraries": tab = .libraries
            default:
                if want.hasPrefix("library:"), let n = Int(want.dropFirst(8)), libraries.indices.contains(n) { tab = .library(libraries[n].id) }
            }
        }
        #endif
    }
}

extension Library {
    var symbol: String {
        switch kind {
        case "show", "anime": "tv"
        case "documentary": "globe.europe.africa"
        default: "film"
        }
    }
}

/// The phone's Libraries tab: one line per library.
struct LibrariesView: View {
    @Environment(AppModel.self) private var app
    @Environment(\.navigate) private var navigate

    var body: some View {
        List(app.session?.libraries ?? []) { library in
            Button { navigate(.library(library)) } label: {
                Label(library.name, systemImage: library.symbol).foregroundStyle(Theme.paper)
            }
        }
        #if os(iOS)
        .scrollContentBackground(.hidden)
        #endif
        .navigationTitle("Libraries")
    }
}

/// Who is signed in where, and signing out.
struct AccountView: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        let s = app.session
        VStack(alignment: .leading, spacing: Theme.isTV ? 30 : 16) {
            Text(s?.user.map { $0.displayName.isEmpty ? $0.username : $0.displayName } ?? "Signed in")
                .font(Theme.isTV ? .system(size: 52, weight: .heavy) : .system(size: 30, weight: .heavy))
                .foregroundStyle(Theme.paper)
            Text("Server: \(s?.client.server.absoluteString ?? "")").foregroundStyle(Theme.paperSoft)
            Text("Muncher \(Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "")").foregroundStyle(Theme.quiet)
            Button("Sign out") { app.signOut() }.buttonStyle(PillStyle(prominent: true)).padding(.top, 20)
            Spacer()
        }
        .padding(Theme.edge)
        .frame(maxWidth: .infinity, alignment: .leading)
        .sidebarDoorway()
    }
}
