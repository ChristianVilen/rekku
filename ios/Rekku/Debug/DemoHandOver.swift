#if DEBUG
  import Foundation
  import RekkuProtocol

  extension DemoMac {
    /// As in Chasm, the old agent stays as it is, and the new one does nothing until its first
    /// prompt.
    func handOver(_ message: HandOver) throws(Refusal) {
      let chat = try conversation(of: message.agent)
      guard let source = agents.first(where: { $0.agent == message.agent }) else {
        throw Refusal(code: .unknownAgent, message: "This agent does not exist any more.")
      }
      if options.refusesHandOver, !hasRefusedHandOver {
        hasRefusedHandOver = true
        throw Refusal(
          code: .rejected, message: "The Mac cannot start this agent: it is not signed in.")
      }
      let hasWaitingPrompt = chat.state.queued.contains { [.queued, .sending].contains($0.state) }
      guard chat.state.turn == nil, chat.state.requests.isEmpty, !hasWaitingPrompt else {
        throw Refusal(
          code: .rejected,
          message:
            "The agent is busy with a turn, a request, or a prompt. Try again when it is idle.")
      }
      guard chat.items.contains(where: { $0.kind == .prompt }) else {
        throw Refusal(
          code: .rejected, message: "Chasm refused this: it has no conversation yet.")
      }
      let id = AgentID(rawValue: "a-handed-over-\(makeNumber())")
      openedAgents[message.action] = id
      Task {
        try? await Task.sleep(for: options.handOverTime)
        addAgent(
          id, from: source, to: message.to, items: chat.items, startedBy: message.action)
      }
    }

    private func addAgent(
      _ id: AgentID, from source: Agent, to kind: AgentKind, items: [ChatItem],
      startedBy action: ActionID
    ) {
      let now = Int(Date.now.timeIntervalSince1970)
      var agent = Agent(
        agent: id, project: source.project, projectId: source.projectId, profile: source.profile,
        worktree: source.worktree, branch: source.branch, status: .idle, since: now,
        title: source.title, kind: kind, uncommitted: source.uncommitted, commits: source.commits,
        main: source.main, added: source.added, deleted: source.deleted,
        startedBy: action)
      let settings = Self.makeSettings(of: agent)
      agent.model = settings.models.first { $0.model == settings.model.now }?.name
      self.settings[id] = settings
      let notice = ChatItem(
        id: ItemID(rawValue: "\(id.rawValue)-notice"), pos: (items.last?.pos ?? 0) + 10, at: now,
        kind: .notice, state: .complete, text: "Handed over from “\(source.chatTitle)”")
      chats[id] = Conversation(
        items: items + [notice], state: ChatState(agent: id, requests: [], queued: []))
      let last = agents.lastIndex { $0.agent == source.agent }
      agents.insert(agent, at: last.map { $0 + 1 } ?? agents.endIndex)
      sendAgents()
    }
  }
#endif
