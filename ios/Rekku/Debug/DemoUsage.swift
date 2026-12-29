#if DEBUG
  import Foundation
  import RekkuProtocol

  // The limits of the plans, and the project IDs of the agents. Everything here is invented.
  extension DemoMac {
    // MARK: - Usage

    /// - Claude has a normal limit, one near its end, and a full one for a group of models.
    /// - The 5-hour limit of Antigravity ends 2 minutes after each connection, so that the app must
    ///   hide it. Both of its limits are for a group.
    static func makeUsage() -> Usage {
      let now = Int(Date.now.timeIntervalSince1970)
      return Usage(plans: [
        PlanUsage(
          kind: .claude, at: now - 240,
          windows: [
            UsageWindow(span: .fiveHours, used: 42, ends: now + 2 * 3600),
            UsageWindow(span: .sevenDays, used: 93, ends: now + 3 * 86_400),
            UsageWindow(span: .sevenDays, used: 104, ends: now + 4 * 86_400, group: "Opus"),
          ]),
        PlanUsage(
          kind: .agy, at: now - 3 * 3600,
          windows: [
            UsageWindow(span: .fiveHours, used: 7, ends: now + 120, group: "Gemini Models"),
            UsageWindow(
              span: .sevenDays, used: 18, ends: now + 5 * 86_400, group: "Gemini Models"),
          ]),
      ])
    }

    // MARK: - Projects

    /// The only agent of the second project with the name `garden`.
    static let otherGardenAgent = AgentID(rawValue: "a-roses")
    static let otherGarden = Project(
      project: ProjectID(rawValue: "p-garden-2"), name: "garden", profile: personalProfile,
      kind: .claude, worktrees: true)

    /// Gives each agent the ID and profile of its project, and adds `otherGardenAgent` below the
    /// first `garden`.
    func addProjectIDs() {
      for index in agents.indices {
        let project = projects.first { $0.name == agents[index].project }
        agents[index].projectId = project?.project
        agents[index].profile = project?.profile
      }
      let agent = Agent(
        agent: Self.otherGardenAgent, project: Self.otherGarden.name,
        projectId: Self.otherGarden.project, profile: Self.otherGarden.profile, worktree: "roses",
        branch: "roses", status: .idle, since: Int(Date.now.timeIntervalSince1970) - 5400,
        title: "Draw a map of the roses", kind: .claude, model: "Claude Opus")
      let last = agents.lastIndex { $0.project == agent.project && !$0.snoozed }
      agents.insert(agent, at: last.map { $0 + 1 } ?? agents.endIndex)
      chats[agent.agent] = Self.chat(
        agent.agent,
        [(.prompt, "Draw a map of the roses."), (.reply, "The map has 12 roses in 3 beds.")])
    }
  }
#endif
