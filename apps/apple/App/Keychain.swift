import Foundation
import Security

/// The sign-in token, kept in the Keychain (one per server address).
enum Keychain {
    private static let service = "tv.muncher.app.token"

    static func token(for server: String) -> String? {
        var query = base(server)
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var out: AnyObject?
        guard SecItemCopyMatching(query as CFDictionary, &out) == errSecSuccess, let data = out as? Data else { return nil }
        return String(data: data, encoding: .utf8)
    }

    /// Stores the token, or removes it when nil.
    static func setToken(_ token: String?, for server: String) {
        SecItemDelete(base(server) as CFDictionary)
        guard let token else { return }
        var item = base(server)
        item[kSecValueData as String] = Data(token.utf8)
        item[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
        SecItemAdd(item as CFDictionary, nil)
    }

    private static func base(_ server: String) -> [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: server]
    }
}
