import Foundation
import Observation

/// The projects that the owner folded in the agent list. This device keeps them.
@MainActor
@Observable
final class FoldedProjects {
  static let shared = FoldedProjects()

  private static let storageKey = "rekku.foldedProjectGroups"
  private static let oldStorageKey = "rekku.foldedProjects"

  private var keys: Set<String> {
    didSet { UserDefaults.standard.set(keys.sorted(), forKey: Self.storageKey) }
  }

  /// The projects that an older version of the app folded. It knew only their names. Each one counts
  /// until the owner opens a project with that name.
  private var oldNames: Set<String> {
    didSet { UserDefaults.standard.set(oldNames.sorted(), forKey: Self.oldStorageKey) }
  }

  private init() {
    keys = Set(UserDefaults.standard.stringArray(forKey: Self.storageKey) ?? [])
    oldNames = Set(UserDefaults.standard.stringArray(forKey: Self.oldStorageKey) ?? [])
  }

  func contains(_ project: AgentProject) -> Bool {
    keys.contains(project.id.storageKey) || oldNames.contains(project.name)
  }

  /// `projects` are all projects of the list, so that another one with the same name stays folded.
  func toggle(_ project: AgentProject, in projects: [AgentProject]) {
    guard contains(project) else {
      keys.insert(project.id.storageKey)
      return
    }
    if oldNames.remove(project.name) != nil {
      keys.formUnion(projects.filter { $0.name == project.name }.map(\.id.storageKey))
    }
    keys.remove(project.id.storageKey)
  }
}

extension AgentProject.ID {
  fileprivate var storageKey: String {
    switch self {
    case .project(let id): "id:\(id.rawValue)"
    case .name(let name): "name:\(name)"
    }
  }
}
