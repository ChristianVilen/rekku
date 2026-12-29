#if DEBUG
  import Foundation
  import RekkuProtocol

  /// What a setup of the demo makes: an agent with its first prompt.
  struct DemoSetupJob {
    let project: ProjectID
    let branch: String
    let kind: AgentKind
    let text: String
    var images: [ChatImage]?
    var startedBy: ActionID?
    var model: String?
    var effort: String?
    /// `true` when `npm install` fails.
    var fails = false
    var task: Task<Void, Never>?
  }

  // New agents and the setups of their worktrees. Everything here is invented.
  extension DemoMac {
    /// Its setup stopped, and Chasm keeps its prompt.
    static let setupStoppedAgent = AgentID(rawValue: "a-harvest")

    static let workProfile = Profile(label: "Work", color: "#8caaee")
    static let personalProfile = Profile(label: "Personal", color: "#a6d189")

    static func makeProjects() -> [Project] {
      func project(
        _ name: String, _ kind: AgentKind?, profile: Profile? = nil, worktrees: Bool = true
      ) -> Project {
        Project(
          project: ProjectID(rawValue: "p-\(name)"), name: name, profile: profile, kind: kind,
          worktrees: worktrees)
      }
      return [
        project("weather-app", .claude, profile: workProfile),
        project("notes-server", .agy, profile: workProfile),
        project("garden", .claude, profile: personalProfile),
        otherGarden,
        project("travel-blog", nil, profile: personalProfile, worktrees: false),
        project("cookbook", .claude, profile: personalProfile),
        project("bird-watch", nil),
      ]
    }

    /// One with an agent, one that runs until the owner stops it, and one that stopped before it had
    /// an agent, in a project without other agents.
    static func makeSetups() -> [Setup] {
      let now = Int(Date.now.timeIntervalSince1970)
      return [
        Setup(
          setup: SetupID(rawValue: "s-harvest"), attempt: AttemptID(rawValue: "t-harvest"),
          project: "garden", branch: "harvest", agent: setupStoppedAgent, state: .stopped,
          step: "npm install", message: installMessage, output: installOutput, canSkip: true,
          since: now - 200),
        Setup(
          setup: SetupID(rawValue: "s-share"), attempt: AttemptID(rawValue: "t-share"),
          project: "notes-server", branch: "share-links", state: .running,
          step: "Create the worktree", since: now - 40),
        Setup(
          setup: SetupID(rawValue: "s-birds"), attempt: AttemptID(rawValue: "t-birds"),
          project: "bird-watch", state: .stopped, step: "Create the worktree",
          message: "Git could not make the worktree.",
          output: "fatal: 'nest-map' is already used by another worktree", since: now - 500),
      ]
    }

    static func makeSetupJobs() -> [SetupID: DemoSetupJob] {
      [
        SetupID(rawValue: "s-harvest"): DemoSetupJob(
          project: ProjectID(rawValue: "p-garden"), branch: "harvest", kind: .claude,
          text: "Count the apples of each tree."),
        SetupID(rawValue: "s-share"): DemoSetupJob(
          project: ProjectID(rawValue: "p-notes-server"), branch: "share-links", kind: .agy,
          text: "Share a note with a link."),
        SetupID(rawValue: "s-birds"): DemoSetupJob(
          project: ProjectID(rawValue: "p-bird-watch"), branch: "nest-map", kind: .claude,
          text: "Show the nests on a map."),
      ]
    }

    private static let installMessage = "The command failed with the exit code 1."
    private static let installOutput = """
      npm error code ENOTFOUND
      npm error syscall getaddrinfo
      npm error network request to https://registry.example.com/chart failed
      npm error network This is a problem related to network connectivity.
      """

    // MARK: - Actions

    func newAgent(_ message: NewAgent) throws(Refusal) {
      guard let index = projects.firstIndex(where: { $0.project == message.project }) else {
        throw Refusal(code: .unknownProject, message: "This project does not exist any more.")
      }
      if options.refusesStart, !hasRefusedStart {
        hasRefusedStart = true
        throw Refusal(code: .rejected, message: "Git could not read the project's main branch.")
      }
      let hasPrompt = message.text != nil || message.images != nil
      guard hasPrompt == (message.place == .worktree) else {
        throw Refusal(code: .badMessage, message: "The prompt does not fit the place.")
      }
      guard message.place == .worktree || (message.model == nil && message.effort == nil) else {
        throw Refusal(code: .badMessage, message: "The settings do not fit the place.")
      }
      projects[index].kind = message.kind
      sendToAll(.projects(ProjectList(projects: projects)))
      let starter = options.forgetsStarts ? nil : message.action
      guard message.place == .worktree else {
        Task {
          try? await Task.sleep(for: .seconds(1))
          addAgent(
            project: message.project, branch: "main", isMain: true, kind: message.kind,
            startedBy: starter)
        }
        return
      }
      let words = (message.text ?? "new images").lowercased().split { !$0.isLetter }
      let branch = words.prefix(3).joined(separator: "-")
      let id = SetupID(rawValue: message.action.rawValue)
      setupJobs[id] = DemoSetupJob(
        project: message.project, branch: branch, kind: message.kind, text: message.text ?? "",
        images: message.images, startedBy: starter, model: message.model, effort: message.effort,
        fails: options.stopsSetup)
      setups.append(
        Setup(
          setup: id, attempt: AttemptID(rawValue: message.action.rawValue),
          project: projects[index].name, branch: branch, state: .running,
          step: "Create the worktree",
          since: Int(Date.now.timeIntervalSince1970)))
      runSetup(id)
    }

    func changeSetup(_ message: SetupChange) throws(Refusal) {
      guard let setup = setups.first(where: { $0.setup == message.setup }),
        setup.attempt == message.attempt
      else {
        throw Refusal(code: .outdated, message: "Another attempt runs by now.")
      }
      switch message.operation {
      case .retry:
        setupJobs[setup.setup]?.fails = false
        startAttempt(message)
        runSetup(setup.setup)
      case .skip:
        guard setup.canSkip else {
          throw Refusal(code: .rejected, message: "The setup needs this step.")
        }
        startAttempt(message)
        finishSetup(setup.setup)
      case .stop:
        stopSetup(setup)
      case .dismiss:
        guard setup.agent == nil, setup.state == .stopped else {
          throw Refusal(code: .rejected, message: "Archive the agent instead.")
        }
        removeSetup(setup.setup)
      case .unknown:
        throw Refusal(code: .badMessage, message: "This operation is unknown.")
      }
    }

    // MARK: - Setups

    private func startAttempt(_ message: SetupChange) {
      update(message.setup) {
        $0.attempt = AttemptID(rawValue: message.action.rawValue)
        $0.state = .running
        $0.message = nil
        $0.output = nil
        $0.canSkip = false
        $0.since = Int(Date.now.timeIntervalSince1970)
      }
      if let agent = setups.first(where: { $0.setup == message.setup })?.agent {
        setStatus(.idle, of: agent)
      }
    }

    private func runSetup(_ id: SetupID) {
      setupJobs[id]?.task?.cancel()
      setupJobs[id]?.task = Task {
        if setups.first(where: { $0.setup == id })?.agent == nil {
          update(id) { $0.step = "Create the worktree" }
          try? await Task.sleep(for: .seconds(5))
          guard !Task.isCancelled, let job = setupJobs[id] else { return }
          guard !options.removesWorktree else {
            removeSetup(id)
            return
          }
          let agent = addAgent(
            project: job.project, branch: job.branch, isMain: false, kind: job.kind,
            startedBy: job.startedBy, model: job.model, effort: job.effort)
          update(id) {
            $0.agent = agent
            $0.branch = job.branch
          }
        }
        update(id) { $0.step = "npm install" }
        try? await Task.sleep(for: .seconds(6))
        guard !Task.isCancelled, let job = setupJobs[id] else { return }
        if job.fails {
          fail(id, message: Self.installMessage, output: Self.installOutput)
        } else {
          finishSetup(id)
        }
      }
    }

    private func stopSetup(_ setup: Setup) {
      setupJobs[setup.setup]?.task?.cancel()
      update(setup.setup) { $0.state = .stopping }
      setupJobs[setup.setup]?.task = Task {
        try? await Task.sleep(for: .seconds(1.5))
        guard !Task.isCancelled else { return }
        if setup.agent == nil {
          removeSetup(setup.setup)
        } else {
          fail(setup.setup, message: "You stopped the setup.", output: nil)
        }
      }
    }

    private func fail(_ id: SetupID, message: String, output: String?) {
      update(id) {
        $0.state = .stopped
        $0.message = message
        $0.output = output
        $0.canSkip = true
      }
      if let agent = setups.first(where: { $0.setup == id })?.agent {
        setStatus(.waiting, reason: .setupStopped, of: agent)
      }
    }

    /// The agent gets its prompt now.
    private func finishSetup(_ id: SetupID) {
      let agent = setups.first { $0.setup == id }?.agent
      let job = setupJobs[id]
      removeSetup(id)
      guard let agent, let job else { return }
      startTurn(with: job.text, images: job.images, in: agent)
    }

    private func removeSetup(_ id: SetupID) {
      setupJobs[id]?.task?.cancel()
      setupJobs[id] = nil
      setups.removeAll { $0.setup == id }
      sendToAll(.setups(SetupList(setups: setups)))
    }

    private func update(_ id: SetupID, _ change: (inout Setup) -> Void) {
      guard let index = setups.firstIndex(where: { $0.setup == id }) else { return }
      change(&setups[index])
      sendToAll(.setups(SetupList(setups: setups)))
    }

    @discardableResult
    private func addAgent(
      project: ProjectID, branch: String, isMain: Bool, kind: AgentKind, startedBy: ActionID?,
      model: String? = nil, effort: String? = nil
    ) -> AgentID {
      let id = AgentID(rawValue: "a-new-\(makeNumber())")
      let targetProject = projects.first { $0.project == project }
      var agent = Agent(
        agent: id, project: targetProject?.name ?? "",
        projectId: project, profile: targetProject?.profile, worktree: branch, branch: branch,
        status: .idle, since: Int(Date.now.timeIntervalSince1970), kind: kind,
        model: kind == .agy ? "Gemini" : "Claude Opus", main: isMain, startedBy: startedBy)
      let settings = Self.makeSettings(of: agent, model: model, effort: effort)
      self.settings[id] = settings
      agent.model = settings.models.first { $0.model == settings.model.now }?.name
      chats[id] = Conversation(items: [], state: ChatState(agent: id, requests: [], queued: []))
      let last = agents.lastIndex { $0.projectId == project }
      agents.insert(agent, at: last.map { $0 + 1 } ?? agents.endIndex)
      sendAgents()
      return id
    }
  }
#endif
