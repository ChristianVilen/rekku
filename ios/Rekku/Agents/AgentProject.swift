import RekkuProtocol

/// One project of the agent list, with its worktrees. The order is the order of the server, which
/// puts the projects with active agents first.
struct AgentProject: Equatable, Identifiable {
  /// Two projects can have the same name, so the name counts only without a project ID.
  enum ID: Hashable {
    case project(ProjectID)
    case name(String)
  }

  let id: ID
  let name: String
  fileprivate(set) var worktrees: [AgentWorktree] = []

  init(id: ID, name: String) {
    self.id = id
    self.name = name
  }

  var agents: [Agent] { worktrees.flatMap(\.agents) }

  /// The branches of its agents. It tells two projects with the same name apart, because the server
  /// sends nothing else that does.
  var branchList: String {
    worktrees.compactMap(\.agents.first?.branchTitle).joined(separator: ", ")
  }

  /// Groups the agents by project and by worktree. A group has the place of its first agent.
  static func projects(for agents: [Agent]) -> [AgentProject] {
    var projects: [AgentProject] = []
    for agent in agents {
      let place = projects.firstIndex { $0.id == agent.projectGroup }
      let index = place ?? projects.endIndex
      if place == nil {
        projects.append(AgentProject(id: agent.projectGroup, name: agent.project))
      }

      if let worktree = projects[index].worktrees.firstIndex(where: { $0.name == agent.worktree }) {
        projects[index].worktrees[worktree].agents.append(agent)
      } else {
        projects[index].worktrees.append(AgentWorktree(name: agent.worktree, agents: [agent]))
      }
    }
    return projects
  }

  /// Keeps `agentProjects` in the server's order, then appends projects from `setups` and remaining
  /// empty projects from `startable` in Chasm's sidebar order.
  static func merge(
    agentProjects: [AgentProject], startable: [Project], setups: [Setup]
  ) -> [AgentProject] {
    var seenIDs: Set<ID> = []
    var matchedStartable: Set<ProjectID> = []
    var seenNames: Set<String> = []
    var result: [AgentProject] = []
    for project in agentProjects {
      guard seenIDs.insert(project.id).inserted else { continue }
      result.append(project)
      seenNames.insert(project.name)
      if let resolved = startable.project(for: project.id) {
        matchedStartable.insert(resolved.project)
      }
    }
    for setup in setups where seenNames.insert(setup.project).inserted {
      if let matched = startable.first(where: {
        $0.name == setup.project && !matchedStartable.contains($0.project)
      }) {
        matchedStartable.insert(matched.project)
        let id = ID.project(matched.project)
        if seenIDs.insert(id).inserted {
          result.append(AgentProject(id: id, name: matched.name))
        }
      } else {
        let id = ID.name(setup.project)
        if seenIDs.insert(id).inserted {
          result.append(AgentProject(id: id, name: setup.project))
        }
      }
    }
    for project in startable where matchedStartable.insert(project.project).inserted {
      let id = ID.project(project.project)
      guard seenIDs.insert(id).inserted else { continue }
      result.append(AgentProject(id: id, name: project.name))
    }
    return result
  }
}

/// The agents that work in one worktree. All of them have the same branch and the same line counts.
struct AgentWorktree: Equatable, Identifiable {
  let name: String
  fileprivate(set) var agents: [Agent]

  var id: String { name }
}

extension Agent {
  /// The project under which the app shows the agent.
  var projectGroup: AgentProject.ID {
    projectId.map { .project($0) } ?? .name(project)
  }
}

extension [AgentProject] {
  var agents: [Agent] { flatMap(\.agents) }

  /// The first agent with `status` below `current` in the list, or from the top when there is none.
  func next(_ status: AgentStatus, after current: AgentID?) -> AgentID? {
    let agents = agents
    let start = agents.firstIndex { $0.agent == current }.map { $0 + 1 } ?? 0
    return (agents[start...] + agents[..<start]).first { $0.status == status }?.agent
  }
}

extension [Project] {
  /// The project in which a new agent of this group starts. `nil` when that is not certain.
  func project(for id: AgentProject.ID) -> Project? {
    switch id {
    case .project(let project): return first { $0.project == project }
    case .name(let name):
      let matches = filter { $0.name == name }
      return matches.count == 1 ? matches.first : nil
    }
  }
}

extension Sequence<String> {
  /// The names that are there more than once.
  var repeated: Set<String> {
    var seen: Set<String> = []
    return Set(filter { !seen.insert($0).inserted })
  }
}
