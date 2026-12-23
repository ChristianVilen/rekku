import Foundation
import Observation

/// The paired hosts. The list goes in `UserDefaults`, and each token goes in the Keychain with
/// the host name as the account.
///
/// The list can hold more than one host. The app shows the first one.
@MainActor
@Observable
final class HostStore {
  enum Backing {
    case persistent(UserDefaults, Keychain)
    /// Keeps hosts and tokens in memory only, for the `-demo` launch argument.
    case memory
  }

  private(set) var hosts: [PairedHost] = []

  @ObservationIgnored private let backing: Backing
  @ObservationIgnored private var memoryTokens: [String: String] = [:]

  private static let defaultsKey = "pairedHosts"

  init(backing: Backing) {
    self.backing = backing
    if case .persistent(let defaults, _) = backing,
      let data = defaults.data(forKey: Self.defaultsKey)
    {
      hosts = (try? JSONDecoder().decode([PairedHost].self, from: data)) ?? []
    }
  }

  /// Puts the host first in the list. A host with the same name is replaced.
  func add(_ host: PairedHost, token: String) throws {
    switch backing {
    case .persistent(_, let keychain): try keychain.set(token, account: host.host)
    case .memory: memoryTokens[host.host] = token
    }
    hosts.removeAll { $0.host == host.host }
    hosts.insert(host, at: 0)
    save()
  }

  func remove(_ host: PairedHost) throws {
    hosts.removeAll { $0.host == host.host }
    save()
    switch backing {
    case .persistent(_, let keychain): try keychain.delete(account: host.host)
    case .memory: memoryTokens[host.host] = nil
    }
  }

  func token(for host: PairedHost) throws -> String? {
    switch backing {
    case .persistent(_, let keychain): try keychain.get(account: host.host)
    case .memory: memoryTokens[host.host]
    }
  }

  private func save() {
    guard case .persistent(let defaults, _) = backing else { return }
    defaults.set(try? JSONEncoder().encode(hosts), forKey: Self.defaultsKey)
  }
}
