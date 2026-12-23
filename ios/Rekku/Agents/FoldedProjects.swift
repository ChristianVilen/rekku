import Foundation
import Observation

/// The projects that the owner folded in the agent list. This device keeps them.
@MainActor
@Observable
final class FoldedProjects {
  static let shared = FoldedProjects()

  private static let storageKey = "rekku.foldedProjects"

  private var names: Set<String> {
    didSet { UserDefaults.standard.set(names.sorted(), forKey: Self.storageKey) }
  }

  private init() {
    names = Set(UserDefaults.standard.stringArray(forKey: Self.storageKey) ?? [])
  }

  func contains(_ project: String) -> Bool {
    names.contains(project)
  }

  func toggle(_ project: String) {
    if names.remove(project) == nil { names.insert(project) }
  }
}
