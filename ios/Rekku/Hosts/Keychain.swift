import Foundation
import Security

/// Generic passwords of this app in the Keychain. Items stay on this device and are readable
/// after the first unlock.
struct Keychain: Sendable {
  struct Failure: LocalizedError {
    let status: OSStatus

    var errorDescription: String? {
      (SecCopyErrorMessageString(status, nil) as String?) ?? "Keychain error \(status)."
    }
  }

  /// The `kSecAttrService` of each item.
  let service: String

  func get(account: String) throws -> String? {
    var query = itemQuery(account: account)
    query[kSecReturnData as String] = true
    query[kSecMatchLimit as String] = kSecMatchLimitOne
    var result: CFTypeRef?
    let status = SecItemCopyMatching(query as CFDictionary, &result)
    if status == errSecItemNotFound { return nil }
    guard status == errSecSuccess, let data = result as? Data else { throw Failure(status: status) }
    return String(decoding: data, as: UTF8.self)
  }

  func set(_ value: String, account: String) throws {
    let attributes: [String: Any] = [
      kSecValueData as String: Data(value.utf8),
      kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
    ]
    let status = SecItemUpdate(
      itemQuery(account: account) as CFDictionary, attributes as CFDictionary)
    if status == errSecItemNotFound {
      let item = itemQuery(account: account).merging(attributes) { $1 }
      let addStatus = SecItemAdd(item as CFDictionary, nil)
      guard addStatus == errSecSuccess else { throw Failure(status: addStatus) }
    } else if status != errSecSuccess {
      throw Failure(status: status)
    }
  }

  func delete(account: String) throws {
    let status = SecItemDelete(itemQuery(account: account) as CFDictionary)
    guard status == errSecSuccess || status == errSecItemNotFound else {
      throw Failure(status: status)
    }
  }

  private func itemQuery(account: String) -> [String: Any] {
    [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: service,
      kSecAttrAccount as String: account,
    ]
  }
}
