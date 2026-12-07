import SwiftUI
import CoreImage.CIFilterBuiltins
import MuncherKit

/// Sign in: type the server's address, then approve the code shown here on another device
/// (`/link` on the server, or scan the QR code), or type a user name and password (and, for an
/// account with two-factor sign-in, a code from the authenticator app or a recovery code).
struct SignInView: View {
    private enum Step: Equatable {
        case server
        case code(URL, DeviceCode)
        case password(URL)
    }

    @Environment(AppModel.self) private var app
    @State private var step = Step.server
    @State private var address = ""
    @State private var username = ""
    @State private var password = ""
    /// Asked for after the server answered `totp_required`.
    @State private var needsCode = false
    @State private var code = ""
    @State private var error = ""
    @State private var busy = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Theme.isTV ? 36 : 18) {
                Text("Muncher")
                    .font(Theme.isTV ? .system(size: 76, weight: .heavy) : .system(size: 40, weight: .heavy))
                    .foregroundStyle(Theme.accent)
                switch step {
                case .server: serverStep
                case .code(let server, let code): codeStep(server, code)
                case .password(let server): passwordStep(server)
                }
                if !error.isEmpty {
                    Text(error).foregroundStyle(Theme.error)
                } else if !app.signInNotice.isEmpty {
                    Text(app.signInNotice).foregroundStyle(Theme.error)
                }
            }
            .frame(maxWidth: Theme.isTV ? 1300 : 520, alignment: .leading)
            .padding(Theme.edge)
            .frame(maxWidth: .infinity)
        }
        .onAppear {
            if address.isEmpty { address = app.lastServer }
            #if DEBUG
            // Test runs pass the server in the environment and go straight to the code.
            if step == .server, let s = ProcessInfo.processInfo.environment["MUNCHER_SERVER"], !s.isEmpty {
                address = s
                Task { await submitServer() }
            }
            #endif
        }
    }

    /// Buttons in a row on a TV, one under another on a phone.
    private func buttonRow<C: View>(@ViewBuilder _ content: () -> C) -> some View {
        let layout = Theme.isTV ? AnyLayout(HStackLayout(spacing: 20)) : AnyLayout(VStackLayout(alignment: .leading, spacing: 12))
        return layout { content() }
    }

    // MARK: server

    private var serverStep: some View {
        VStack(alignment: .leading, spacing: Theme.isTV ? 30 : 14) {
            Text("Your Muncher server's address, as you open it in a browser.")
                .foregroundStyle(Theme.paperSoft)
            TextField("192.168.1.20:8080", text: $address)
                .textContentType(.URL)
                .autocorrectionDisabled()
                #if os(iOS)
                .keyboardType(.URL)
                .textInputAutocapitalization(.never)
                .padding(12)
                .background(Theme.surface, in: RoundedRectangle(cornerRadius: 10))
                #endif
                .onSubmit { Task { await submitServer() } }
            Button(busy ? "Connecting…" : "Continue") { Task { await submitServer() } }
                .buttonStyle(PillStyle(prominent: true))
                .disabled(busy)
        }
    }

    private func submitServer() async {
        guard let server = MuncherClient.parseServer(address) else {
            error = "That doesn't look like an address. Try something like 192.168.1.20:8080."
            return
        }
        busy = true
        defer { busy = false }
        error = ""
        let client = MuncherClient(server: server)
        do {
            let info = try await client.systemInfo()
            if info.mode == "setup" {
                error = "This server isn't set up yet. Open \(server.absoluteString) in a browser to finish its setup."
                return
            }
            step = .code(server, try await client.startDeviceSignIn(AppModel.device))
        } catch {
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    // MARK: code

    private func codeStep(_ server: URL, _ code: DeviceCode) -> some View {
        let host = server.absoluteString.replacingOccurrences(of: "http://", with: "").replacingOccurrences(of: "https://", with: "").trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        let link = URL(string: "\(code.verificationPath)?code=\(code.userCode)", relativeTo: server)?.absoluteURL ?? server
        // Side by side on a TV; the QR code under the steps on a phone.
        let layout = Theme.isTV ? AnyLayout(HStackLayout(alignment: .top, spacing: 80)) : AnyLayout(VStackLayout(alignment: .leading, spacing: 24))
        return layout {
            VStack(alignment: .leading, spacing: Theme.isTV ? 28 : 14) {
                Text("1  On \(Theme.isTV ? "your phone or computer" : "another device"), open \(host)\(code.verificationPath)")
                Text("2  Sign in there and enter this code:")
                Text(code.userCode)
                    .font(.system(size: Theme.isTV ? 84 : 44, weight: .heavy, design: .monospaced))
                    .foregroundStyle(Theme.paper)
                    .lineLimit(1)
                    .minimumScaleFactor(0.5)
                    #if os(iOS)
                    .textSelection(.enabled)
                    #endif
                Text("Or scan the QR code with your phone's camera. This screen goes on by itself once the code is approved.")
                    .foregroundStyle(Theme.quiet)
                buttonRow {
                    Button("Use a password instead") { error = ""; step = .password(server) }
                        .buttonStyle(PillStyle())
                    Button("Change server") { error = ""; step = .server }
                        .buttonStyle(PillStyle())
                }
                #if os(iOS)
                Link("Open the sign-in page here", destination: link).foregroundStyle(Theme.accent)
                #endif
            }
            .foregroundStyle(Theme.paperSoft)
            if let qr = Self.qr(link.absoluteString) {
                Image(uiImage: qr)
                    .interpolation(.none)
                    .resizable()
                    .frame(width: Theme.isTV ? 360 : 140, height: Theme.isTV ? 360 : 140)
                    .padding(Theme.isTV ? 20 : 8)
                    .background(.white, in: RoundedRectangle(cornerRadius: 12))
                    .accessibilityLabel("QR code that opens the sign-in page with this code")
            }
        }
        .task(id: code.deviceCode) { await poll(server, code) }
    }

    private func poll(_ server: URL, _ code: DeviceCode) async {
        let client = MuncherClient(server: server)
        let deadline = Date().addingTimeInterval(Double(code.expiresIn))
        while !Task.isCancelled {
            try? await Task.sleep(for: .seconds(max(2, code.interval)))
            if Task.isCancelled { return }
            if Date() > deadline {
                // Ran out: a new code, so the screen stays usable.
                if let fresh = try? await client.startDeviceSignIn(AppModel.device) { step = .code(server, fresh) }
                return
            }
            do {
                if let signed = try await client.pollDeviceSignIn(code.deviceCode) {
                    await app.finishSignIn(server: server, signed)
                    // An account that needs two-factor sign-in stays here, with a fresh code.
                    if app.session == nil, let fresh = try? await client.startDeviceSignIn(AppModel.device) { step = .code(server, fresh) }
                    return
                }
            } catch let e as APIError where e.status == 0 {
                continue // the network blinked; ask again
            } catch {
                self.error = (error as? APIError)?.message ?? error.localizedDescription
                return
            }
        }
    }

    private static func qr(_ text: String) -> UIImage? {
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(text.utf8)
        filter.correctionLevel = "M"
        guard let out = filter.outputImage, let cg = CIContext().createCGImage(out, from: out.extent) else { return nil }
        return UIImage(cgImage: cg)
    }

    // MARK: password

    private func passwordStep(_ server: URL) -> some View {
        VStack(alignment: .leading, spacing: Theme.isTV ? 30 : 14) {
            Text("Sign in to \(server.host() ?? server.absoluteString)").foregroundStyle(Theme.paperSoft)
            TextField("User name", text: $username)
                .textContentType(.username)
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                .padding(12)
                .background(Theme.surface, in: RoundedRectangle(cornerRadius: 10))
                #endif
            SecureField("Password", text: $password)
                .textContentType(.password)
                #if os(iOS)
                .padding(12)
                .background(Theme.surface, in: RoundedRectangle(cornerRadius: 10))
                #endif
                .onSubmit { Task { await signIn(server) } }
            if needsCode {
                VStack(alignment: .leading, spacing: Theme.isTV ? 14 : 6) {
                    Text("Code from your authenticator app, or a recovery code").foregroundStyle(Theme.paperSoft)
                    TextField("123456", text: $code)
                        .textContentType(.oneTimeCode)
                        .autocorrectionDisabled()
                        #if os(iOS)
                        .textInputAutocapitalization(.never)
                        .padding(12)
                        .background(Theme.surface, in: RoundedRectangle(cornerRadius: 10))
                        #endif
                        .onSubmit { Task { await signIn(server) } }
                    Text("Or sign in with a code from another device instead").foregroundStyle(Theme.quiet)
                }
            }
            buttonRow {
                Button(busy ? "Signing in…" : "Sign in") { Task { await signIn(server) } }
                    .buttonStyle(PillStyle(prominent: true))
                    .disabled(busy || username.isEmpty || password.isEmpty || (needsCode && code.trimmingCharacters(in: .whitespaces).isEmpty))
                Button("Use a code instead") {
                    error = ""
                    needsCode = false
                    code = ""
                    Task {
                        if let code = try? await MuncherClient(server: server).startDeviceSignIn(AppModel.device) { step = .code(server, code) }
                    }
                }
                .buttonStyle(PillStyle())
            }
        }
    }

    private func signIn(_ server: URL) async {
        guard !busy, !username.isEmpty, !password.isEmpty else { return }
        busy = true
        defer { busy = false }
        error = ""
        app.signInNotice = ""
        do {
            let signed = try await MuncherClient(server: server).signIn(username: username, password: password, code: needsCode ? code : nil, device: AppModel.device)
            await app.finishSignIn(server: server, signed)
            if app.session != nil {
                password = ""
                code = ""
                needsCode = false
            }
        } catch let e as APIError {
            switch e.code {
            case "totp_required":
                // Keep the name and password; ask for the second factor.
                needsCode = true
            case "totp_invalid":
                needsCode = true
                code = ""
                error = "That code is wrong or was used already."
            case "totp_unreadable":
                needsCode = true
                error = e.message
            case "2fa_setup_required":
                error = AppModel.twoFactorNeeded
            default:
                error = e.message
            }
        } catch {
            self.error = error.localizedDescription
        }
    }
}
