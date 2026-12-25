#if DEBUG
  import Foundation
  import RekkuProtocol

  // The model, the effort, and the mode of each agent, and the tasks in the background. Everything
  // here is invented.
  extension DemoMac {
    // MARK: - Settings

    /// - `workingAgent`: each setting has a value that comes later.
    /// - `longChatAgent`: `auto` is off. The same goes for each agent with Haiku, which also has no
    ///   efforts.
    /// - `doneAgent`: `bypass` is on.
    /// - `questionsAgent`: Antigravity, in `bypass`.
    /// - `limitedAgent`: Antigravity, which did not list its models yet and leaves `bypass` after
    ///   the turn.
    /// - `unknownReasonAgent`: values that the app does not know.
    func makeSettings() -> [AgentID: AgentSettings] {
      var settings: [AgentID: AgentSettings] = [:]
      for agent in agents { settings[agent.agent] = Self.makeSettings(of: agent) }
      settings[Self.workingAgent]?.model = .init(now: "opus", next: "sonnet", when: .nextTurn)
      settings[Self.workingAgent]?.effort = .init(now: "medium", next: "xhigh", when: .nextTurn)
      settings[Self.workingAgent]?.mode = .init(now: .default, next: .plan, when: .soon)
      settings[Self.longChatAgent]?.model.now = "haiku"
      settings[Self.longChatAgent]?.effort.now = nil
      settings[Self.doneAgent]?.mode.now = .bypass
      settings[Self.limitedAgent]?.models = []
      settings[Self.limitedAgent]?.model.now = "gemini-4-neon"
      settings[Self.limitedAgent]?.effort.now = nil
      settings[Self.limitedAgent]?.mode = .init(now: .bypass, next: .default, when: .turnEnd)
      settings[Self.unknownReasonAgent]?.model.now = "claude-next-1"
      settings[Self.unknownReasonAgent]?.effort.now = nil
      settings[Self.unknownReasonAgent]?.mode.now = .unknown("dontAsk")
      for agent in settings.keys { settings[agent]?.updateModes() }
      return settings
    }

    static func makeSettings(
      of agent: Agent, model: String? = nil, effort: String? = nil
    ) -> AgentSettings {
      let models = makeModels(of: agent.kind)
      let start = models.first { $0.model == model } ?? models.first(where: \.isDefault)
      var settings = AgentSettings(
        agent: agent.agent, model: .init(now: start?.model),
        effort: .init(now: effort ?? start?.defaultEffort),
        mode: .init(now: agent.kind == .agy ? .bypass : .default), models: models,
        modes: agent.kind == .agy
          ? [
            .init(mode: .default), .init(mode: .acceptEdits), .init(mode: .plan),
            .init(mode: .bypass),
          ]
          : [
            .init(mode: .default), .init(mode: .acceptEdits), .init(mode: .plan),
            .init(mode: .auto),
            .init(mode: .bypass),
          ])
      settings.updateModes()
      return settings
    }

    static func makeModels(of kind: AgentKind) -> [AgentModel] {
      guard kind != .agy else {
        return [
          AgentModel(
            model: "gemini-4-pro", name: "Gemini 4 Pro", efforts: ["low", "high"],
            defaultEffort: "high", isDefault: true),
          AgentModel(model: "gemini-4-flash", name: "Gemini 4 Flash"),
        ]
      }
      return [
        AgentModel(
          model: "opus", name: "Opus 5.6", description: "For complex work and everyday tasks",
          efforts: ["low", "medium", "high", "xhigh", "max"], defaultEffort: "medium",
          isDefault: true),
        AgentModel(
          model: "sonnet", name: "Sonnet 5.6", description: "Fast, for most coding tasks",
          efforts: ["low", "medium", "high", "xhigh"], defaultEffort: "high"),
        AgentModel(
          model: "opus-long", name: "Opus 5.6 with a long context",
          description: "For very long chats and large projects with many files. It costs more.",
          efforts: ["low", "medium", "high", "ultra"]),
        AgentModel(model: "haiku", name: "Haiku 5.5", description: "For quick answers"),
      ]
    }

    func setModel(_ message: SetModel) throws(Refusal) {
      try refuseSetting()
      try changeSettings(of: message.agent) {
        guard let model = $0.models.first(where: { $0.model == message.model }) else {
          return false
        }
        $0.model.choose(message.model, when: .nextTurn)
        let effort = $0.effort.next ?? $0.effort.now
        if let effort, model.efforts?.contains(effort) != true {
          $0.effort.next = model.defaultEffort ?? model.efforts?.first
          $0.effort.when = $0.effort.next == nil ? nil : .nextTurn
        }
        return true
      }
    }

    func setEffort(_ message: SetEffort) throws(Refusal) {
      try refuseSetting()
      try changeSettings(of: message.agent) {
        guard $0.modelOfNextTurn?.efforts?.contains(message.effort) == true else { return false }
        $0.effort.choose(message.effort, when: .nextTurn)
        return true
      }
    }

    /// Claude changes 2 seconds later. Antigravity changes with the next turn, and restarts for a
    /// change to or from `bypass`: after the turn, or 2 seconds later when none runs.
    func setMode(_ message: SetMode) throws(Refusal) {
      try refuseSetting()
      let isAntigravity = agents.first { $0.agent == message.agent }?.kind == .agy
      let hasTurn = chats[message.agent]?.state.turn != nil
      var isSoon = false
      try changeSettings(of: message.agent) {
        guard $0.modes.contains(where: { $0.mode == message.mode && $0.off == nil }) else {
          return false
        }
        let restarts = message.mode == .bypass || $0.mode.now == .bypass
        let when: SettingTime =
          !isAntigravity || (restarts && !hasTurn) ? .soon : restarts ? .turnEnd : .nextTurn
        isSoon = when == .soon
        $0.mode.choose(message.mode, when: when)
        return true
      }
      guard isSoon else { return }
      Task {
        try? await Task.sleep(for: .seconds(2))
        takeSettings(of: message.agent, at: [.soon])
      }
    }

    /// The agent uses the values that wait for one of these times.
    func takeSettings(of agent: AgentID, at times: Set<SettingTime>) {
      guard var new = settings[agent] else { return }
      new.model.take(at: times)
      new.effort.take(at: times)
      new.mode.take(at: times)
      if let model = new.models.first(where: { $0.model == new.model.now }), model.efforts == nil {
        new.effort = .init()
      }
      new.updateModes()
      guard new != settings[agent] else { return }
      settings[agent] = new
      send(.settings(new), to: agent)
      if let index = agents.firstIndex(where: { $0.agent == agent }),
        let name = new.models.first(where: { $0.model == new.model.now })?.name
      {
        agents[index].model = name
        sendAgents()
      }
    }

    /// `change` returns `false` for a value that the agent does not have.
    private func changeSettings(
      of agent: AgentID, _ change: (inout AgentSettings) -> Bool
    ) throws(Refusal) {
      guard var new = settings[agent] else {
        throw Refusal(code: .unknownAgent, message: "This agent does not exist any more.")
      }
      guard change(&new) else {
        throw Refusal(code: .rejected, message: "The agent does not have this value any more.")
      }
      settings[agent] = new
      send(.settings(new), to: agent)
    }

    private func refuseSetting() throws(Refusal) {
      if options.refusesSettings {
        throw Refusal(code: .rejected, message: "The agent's program did not take the change.")
      }
    }

    // MARK: - Models of a new agent

    func loadModels(_ request: LoadModels) throws(Refusal) -> ModelList {
      if options.failsModels {
        modelsTries += 1
        if modelsTries % 2 == 1 {
          throw Refusal(code: .serverError, message: "The agent's program did not start.")
        }
      }
      guard let project = projects.first(where: { $0.project == request.project }) else {
        throw Refusal(code: .unknownProject, message: "This project does not exist any more.")
      }
      // A project whose agent lists nothing.
      let models = project.name == "travel-blog" ? [] : Self.makeModels(of: request.kind)
      return ModelList(re: request.id, models: models)
    }

    // MARK: - Tasks

    static func makeTasks() -> [AgentID: [RunningTask]] {
      let now = Int(Date.now.timeIntervalSince1970)
      func task(
        _ id: String, _ kind: TaskKind, _ title: String, seconds: Int?, canStop: Bool = true
      ) -> RunningTask {
        RunningTask(
          task: TaskID(rawValue: id), kind: kind, title: title, since: seconds.map { now - $0 },
          canStop: canStop)
      }
      return [
        workingAgent: [
          task("t-dev", .command, "npm run dev", seconds: 4_210),
          task("t-keys", .subagent, "Check the old cache keys", seconds: 180),
          task(
            "t-labels", .subagent,
            "Compare the labels of all charts on small phones, large phones, and tablets",
            seconds: 60),
          task("t-watch", .unknown("monitor"), "Watch the weather log", seconds: nil),
        ],
        doneAgent: [task("t-icons", .command, "npm run icons -- --watch", seconds: 1_300)],
        approvalAgent: [
          task("t-login", .command, "swift run LoginServer", seconds: 300),
          task("t-session", .subagent, "Look for other uses of the session", seconds: 90),
        ],
        lateApprovalAgent: [task("t-oven", .command, "tail -f oven.log", seconds: 700)],
        queueAgent: [
          task("t-shop", .command, "python3 shop.py --port 8000", seconds: 40),
          task("t-fish", .subagent, "Find seven meals without fish", seconds: 20),
        ],
        questionsAgent: [
          task("t-agy", .command, "go run ./cmd/sync", seconds: 500, canStop: false)
        ],
      ]
    }

    func stopTask(_ message: StopTask) throws(Refusal) {
      guard let chat = chats[message.agent] else {
        throw Refusal(code: .unknownAgent, message: "This agent does not exist any more.")
      }
      guard let task = chat.state.tasks?.first(where: { $0.task == message.task }) else {
        throw Refusal(code: .outdated, message: "This task does not run any more.")
      }
      guard task.canStop, task.task.rawValue != "t-session" else {
        throw Refusal(code: .rejected, message: "The agent cannot stop this task.")
      }
      Task {
        try? await Task.sleep(for: .seconds(1))
        changeState(of: message.agent) {
          $0.tasks?.removeAll { $0.task == message.task }
          if $0.tasks?.isEmpty == true { $0.tasks = nil }
        }
      }
    }
  }

  extension AgentSetting {
    fileprivate mutating func choose(_ value: Value, when time: SettingTime) {
      next = value == now ? nil : value
      when = next == nil ? nil : time
    }

    fileprivate mutating func take(at times: Set<SettingTime>) {
      guard let value = next, let time = when, times.contains(time) else { return }
      now = value
      next = nil
      when = nil
    }
  }

  extension AgentSettings {
    fileprivate mutating func updateModes() {
      for index in modes.indices where modes[index].mode == .auto {
        modes[index].off = model.now == "haiku" ? "Unavailable for this model" : nil
      }
    }
  }
#endif
