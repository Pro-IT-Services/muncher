import SwiftUI
import MuncherKit

@main
struct MuncherApp: App {
    @State private var app = AppModel()
    #if os(iOS)
    @UIApplicationDelegateAdaptor private var delegate: AppDelegate
    #endif

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(app)
                .preferredColorScheme(.dark)
                .tint(Theme.accent)
                .onOpenURL { app.open($0) }
        }
    }
}

/// Sign-in until there is a session, then the app's tabs; the player covers everything.
struct RootView: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        ZStack {
            Theme.ground.ignoresSafeArea()
            if app.session == nil {
                SignInView()
            } else {
                MainTabs()
            }
        }
        // One cover for as long as something plays: the next episode replaces the player inside
        // it, without closing and opening again.
        .fullScreenCover(isPresented: Binding(get: { app.playing != nil }, set: { if !$0 { app.playing = nil } })) {
            PlayerHost()
        }
    }
}

#if os(iOS)
/// Lets the player hold a phone sideways while it is open.
final class AppDelegate: NSObject, UIApplicationDelegate {
    static var orientations: UIInterfaceOrientationMask = .allButUpsideDown

    func application(_ application: UIApplication, supportedInterfaceOrientationsFor window: UIWindow?) -> UIInterfaceOrientationMask {
        Self.orientations
    }

    /// Allows only `mask` (nil for every way up again) and turns the screen to it.
    static func lock(_ mask: UIInterfaceOrientationMask?, turnTo turn: UIInterfaceOrientationMask) {
        guard UIDevice.current.userInterfaceIdiom == .phone,
              let scene = UIApplication.shared.connectedScenes.compactMap({ $0 as? UIWindowScene }).first else { return }
        orientations = mask ?? .allButUpsideDown
        var vc = scene.keyWindow?.rootViewController
        while let c = vc {
            c.setNeedsUpdateOfSupportedInterfaceOrientations()
            vc = c.presentedViewController
        }
        scene.requestGeometryUpdate(.iOS(interfaceOrientations: turn)) { _ in }
    }
}
#endif
