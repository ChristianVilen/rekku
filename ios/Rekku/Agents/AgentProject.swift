import RekkuProtocol

/// One project of the agent list, with its worktrees. The order is the order of the server, which
/// is the order of Chasm's sidebar. It never depends on the status.
struct AgentProject: Equatable, Identifiable {
  let name: String
  fileprivate(set) var worktrees: [AgentWorktree] = []

  var id: String { name }

  init(name: String) { self.name = name }

  var agents: [Agent] { worktrees.flatMap(\.agents) }

  /// Groups the agents by project and by worktree. A group has the place of its first agent.
  static func projects(for agents: [Agent]) -> [AgentProject] {
    var projects: [AgentProject] = []
    for agent in agents {
      let place = projects.firstIndex { $0.name == agent.project }
      let index = place ?? projects.endIndex
      if place == nil { projects.append(AgentProject(name: agent.project)) }

      if let worktree = projects[index].worktrees.firstIndex(where: { $0.name == agent.worktree }) {
        projects[index].worktrees[worktree].agents.append(agent)
      } else {
        projects[index].worktrees.append(AgentWorktree(name: agent.worktree, agents: [agent]))
      }
    }
    return projects
  }
}

/// The agents that work in one worktree. All of them have the same branch and the same line counts.
struct AgentWorktree: Equatable, Identifiable {
  let name: String
  fileprivate(set) var agents: [Agent]

  var id: String { name }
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
