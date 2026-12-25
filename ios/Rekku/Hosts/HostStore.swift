import Foundation
import Observation
import os

private let logger = Logger(subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "hosts")

/// The paired host. It goes in `UserDefaults`, and its token goes in the Keychain with the host
/// name as the account.
///
/// The saved form is a list, but the app supports one Mac, so the list has at most one host.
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
      // Older versions kept the host before when the owner paired with another Mac.
      if hosts.count > 1 { keepOnly(hosts.first) }
    }
  }

  /// Makes `host` the only host. When the token cannot be saved, the old host stays.
  func replaceAll(with host: PairedHost, token: String) throws {
    switch backing {
    case .persistent(_, let keychain): try keychain.set(token, account: host.host)
    case .memory: memoryTokens[host.host] = token
    }
    keepOnly(host)
  }

  func removeAll() {
    keepOnly(nil)
  }

  private func keepOnly(_ host: PairedHost?) {
    let others = hosts.filter { $0.host != host?.host }
    hosts = host.map { [$0] } ?? []
    save()
    for other in others { deleteToken(of: other) }
  }

  private func deleteToken(of host: PairedHost) {
    switch backing {
    case .persistent(_, let keychain):
      do {
        try keychain.delete(account: host.host)
      } catch {
        logger.error("Could not delete a token: \(error.localizedDescription, privacy: .public)")
      }
    case .memory:
      memoryTokens[host.host] = nil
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
