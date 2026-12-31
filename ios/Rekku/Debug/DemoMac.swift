#if DEBUG
  import Foundation
  import RekkuProtocol

  /// An invented Mac with agents that work, wait, and answer. All sockets of the app share it, so
  /// its state stays over a reconnect.
  ///
  /// - A prompt starts a turn: a tool runs, and a reply streams in 10 parts per second.
  /// - A prompt during a turn is queued. A steering prompt goes in after the current step, the
  ///   others when the turn ends.
  /// - An answer to a request lets the turn go on.
  /// - The agent with the reason `signedOut` rejects each prompt.
  /// - About 17 seconds after the first connection, a working agent starts to wait.
  /// - A busy agent cannot be archived. The undo of an archive works 2 seconds after it, but not for
  ///   `emptyAgent`, which never got a prompt.
  /// - Three agents are snoozed, one in each way. The one until a time has an open request, so its
  ///   archive fails.
  /// - Three agents have dev servers. The agent "Add a dark mode" has one for each special case, see
  ///   `DemoPreview.swift`.
  /// - A new agent in a worktree has a setup of about 11 seconds before it gets its prompt. Three
  ///   setups are there from the start, see `DemoSetups.swift`.
  /// - Some agents have changed files, see `DemoChanges.swift`.
  /// - Each agent has settings, and some have tasks in the background, see `DemoSettings.swift`.
  /// - Each agent has a draft, and queued prompts can change, see `DemoDrafts.swift`.
  /// - The project `cookbook` has one agent for each special case, see `DemoCases.swift`.
  /// - The search finds open, archived, and past chats, see `DemoSearch.swift`.
  /// - An idle agent can be handed over to the other kind, see `DemoHandOver.swift`.
  @MainActor
  final class DemoMac {
    struct Options {
      var stallAfter: Duration?
      var outdatedAfter: Duration?
      var portsAfter: Duration = .zero
      var losesAnswers = false
      var failsUploads = false
      var uploadTime: Duration = .seconds(1)
      var refusesStart = false
      var stopsSetup = false
      var forgetsStarts = false
      var removesWorktree = false
      var failsChanges = false
      var refusesSettings = false
      var failsModels = false
      var approvalAfter: Duration = .seconds(5)
      var repeatsApprovals = false
      var failsContent = false
      var macDraftAfter: Duration?
      var conflicts = false
      var editsOnMac = false
      var promptGoesAfter: Duration?
      var hasSearch = true
      var searchTime: Duration = .milliseconds(300)
      var failsSearch = false
      var indexesSearch = false
      var contentTime: Duration = .milliseconds(400)
      var refusesOpen = false
      var refusesHandOver = false
      var handOverTime: Duration = .seconds(1)
    }

    struct Refusal: Error {
      let code: ErrorCode
      let message: String
    }

    struct Conversation {
      var items: [ChatItem]
      var state: ChatState
    }

    /// One step of a turn.
    enum Step {
      case activity(ItemKind, String)
      case reply(String)
      /// Stops the turn until the owner answers.
      case ask(OpenRequest, AgentReason)
    }

    let options: Options
    let images = DemoImages()
    var agents = DemoMac.makeAgents() + DemoMac.makeCaseAgents()
    var automations = DemoMac.makeAutomations()
    var chats = DemoMac.makeChats()
    var projects = DemoMac.makeProjects()
    var setups = DemoMac.makeSetups()
    var setupJobs = DemoMac.makeSetupJobs()
    var hasRefusedStart = false
    /// The changed files of each worktree, see `DemoChanges.swift`.
    var changedFiles = DemoMac.makeChangedFiles()
    var changesTries = 0
    var diffTries = 0
    /// See `DemoSettings.swift`.
    var settings: [AgentID: AgentSettings] = [:]
    var modelsTries = 0
    /// See `DemoDrafts.swift`.
    var writings: [AgentID: Writing]
    var promptFiles = DemoMac.makePromptFiles()
    /// The answers to the saves.
    var savedRevisions: [ActionID: Int] = [:]
    /// The drafts and edits that changed "on the Mac" already.
    var macChanged: Set<String> = []
    /// See `DemoSearch.swift`.
    var pastChats = DemoMac.makePastChats()
    var searchTries = 0
    var firstSearch: ContinuousClock.Instant?
    var hasRefusedOpen = false
    var hasRefusedHandOver = false
    /// The answers to `continueChat` and `handOver`.
    var openedAgents: [ActionID: AgentID] = [:]
    var archives: [AgentID: Archived] = [:]
    private var chasm = Chasm(state: .connected)
    private var manualAwakeUntil: Date?

    private var servers: [DemoServer] = []
    private var hasStarted = false
    private var turns: [AgentID: Task<Void, Never>] = [:]
    private var answers: [ActionID: Refusal?] = [:]
    private var agentTitles: [AgentID: String?] = [:]
    private var nextNumber = 1

    struct Archived {
      let agent: Agent
      let chat: Conversation
      let index: Int
      let action: ActionID
      /// Until then, "Chasm" stops the agent and refuses to restore it.
      let stopsUntil: ContinuousClock.Instant
    }

    init(options: Options = .init()) {
      self.options = options
      writings = Self.makeWritings(options: options)
      addProjectIDs()
      countLines()
      settings = makeSettings()
      for run in automations {
        if let chat = run.chat, settings[chat.agent] == nil {
          settings[chat.agent] = Self.makeSettings(of: chat)
        }
      }
      for (agent, tasks) in Self.makeTasks() { chats[agent]?.state.tasks = tasks }
      connectWritings()
    }

    // MARK: - Connections

    var isAvailable: Bool { chasm.state == .connected }

    func connect(_ server: DemoServer) {
      servers.append(server)
      server.push(.chasm(chasm))
      server.push(.agents(AgentList(agents: agents)))
      server.push(.projects(ProjectList(projects: projects)))
      server.push(.automations(AutomationList(automations: automations)))
      server.push(.setups(SetupList(setups: setups)))
      server.push(.usage(Self.makeUsage()))
      server.push(.awake(awake))
      if !hasStarted {
        hasStarted = true
        start()
      }
    }

    func disconnect(_ server: DemoServer) {
      servers.removeAll { $0 === server }
    }

    private func start() {
      let loop = Array(repeating: Self.longWork, count: 40).flatMap(\.self)
      play(loop, in: Self.workingAgent)
      play(Self.workBeforeApproval, in: Self.laterWaitingAgent)
      playMacAnswers()
      playLateApproval()
      if let outdatedAfter = options.outdatedAfter {
        Task { [weak self] in
          try? await Task.sleep(for: outdatedAfter)
          self?.setChasm(
            Chasm(
              state: .outdated,
              message: "Chasm on the Mac has a new version. Run `just chasm-bridge` on the Mac."))
          try? await Task.sleep(for: .seconds(20))
          self?.setChasm(Chasm(state: .connecting, message: "Rekku connects to Chasm."))
          try? await Task.sleep(for: .seconds(5))
          self?.setChasm(Chasm(state: .connected))
        }
      }
    }

    /// While the chat of `macAnswersAgent` is open, its request changes every 12 seconds as if the
    /// owner answered on the Mac: an approval, a question, two questions, no request, and again.
    private func playMacAnswers() {
      let agent = Self.macAnswersAgent
      Task { [weak self] in
        var step = 0
        while let self {
          try? await Task.sleep(for: .seconds(step == 0 ? 6 : 12))
          guard servers.contains(where: { $0.openAgent == agent }) else { continue }
          step += 1
          let request = Self.macAnswersRequest(step: step)
          changeState(of: agent) { $0.requests = [request].compactMap(\.self) }
          let reason: AgentReason = request?.kind == .approval ? .approval : .question
          setStatus(
            request == nil ? .working : .waiting, reason: request == nil ? nil : reason, of: agent)
        }
      }
    }

    /// Some seconds after the chat of `lateApprovalAgent` opens, it asks for an approval. With
    /// `repeatsApprovals`, the "Mac" answers each time, and the agent adds items and asks again.
    private func playLateApproval() {
      let agent = Self.lateApprovalAgent
      Task { [weak self] in
        while let self, !servers.contains(where: { $0.openAgent == agent }) {
          try? await Task.sleep(for: .milliseconds(100))
        }
        guard let self else { return }
        try? await Task.sleep(for: options.approvalAfter)
        for step in 0... {
          // As from the real server, the tool call comes before its request.
          var tool = add(
            .tool, "Running \(Self.lateCommand)", state: .running, detail: true, to: agent)
          await play(.ask(Self.lateApproval(step: step), .approval), in: agent)
          guard options.repeatsApprovals else { return }
          try? await Task.sleep(for: .seconds(2))
          changeState(of: agent) { $0.requests = [] }
          setStatus(.working, of: agent)
          tool.state = .complete
          update(tool, in: agent)
          for number in 0..<Int.random(in: 0...20) {
            try? await Task.sleep(for: .milliseconds(Int.random(in: 1...120)))
            switch Int.random(in: 0..<10) {
            case 0: add(.reply, Self.lateReply, to: agent)
            case 1: add(.reply, Self.markdownSample, to: agent)
            case 2: add(.reply, "Day \(number) is fine.", to: agent)
            default: add(.tool, "Read oven-\(number).log", detail: true, to: agent)
            }
          }
        }
      }
    }

    private func setChasm(_ state: Chasm) {
      chasm = state
      sendToAll(.chasm(state))
    }

    func sendToAll(_ message: ServerMessage) {
      for server in servers { server.push(message) }
    }

    func send(_ message: ServerMessage, to agent: AgentID) {
      for server in servers where server.openAgent == agent { server.push(message) }
    }

    // MARK: - Actions

    func hasRun(_ action: ActionID) -> Bool {
      answers.keys.contains(action)
    }

    /// Runs an action one time. Returns the refusal, or `nil` when the action worked.
    func run<Message>(
      _ action: ActionID, _ message: Message, _ body: (Message) throws(Refusal) -> Void
    ) -> Refusal? {
      guard isAvailable else {
        return Refusal(code: .chasmUnavailable, message: "Chasm does not answer.")
      }
      if let answer = answers[action] { return answer }
      var refusal: Refusal?
      do {
        try body(message)
      } catch {
        refusal = error
      }
      // The app sends the same action again after this code.
      if refusal?.code != .chasmUnavailable { answers.updateValue(refusal, forKey: action) }
      return refusal
    }

    func prompt(_ message: Prompt) throws(Refusal) {
      let chat = try conversation(of: message.agent)
      if message.agent == Self.signedOutAgent {
        throw Refusal(code: .rejected, message: "Claude is signed out. Sign in on the Mac.")
      }
      if chat.state.turn == nil {
        startTurn(with: message.text, images: message.images, in: message.agent)
      } else {
        promptFiles[message.action] = try files(message.files)
        changeState(of: message.agent) {
          $0.queued.append(
            QueuedPrompt(
              prompt: message.action, text: message.text, images: message.images,
              mode: message.mode, state: .queued, editable: true))
        }
      }
    }

    func changeQueued(_ message: QueuedChange) throws(Refusal) {
      let chat = try conversation(of: message.agent)
      guard let prompt = chat.state.queued.first(where: { $0.prompt == message.prompt }) else {
        throw Refusal(code: .outdated, message: "The agent already has this prompt.")
      }
      switch message.operation {
      case .edit:
        try beginEdit(of: prompt, message)
      case .sendNow, .resend:
        deliver(prompt, to: message.agent)
      case .remove:
        remove(prompt, from: message.agent)
      case .discard, .unknown:
        changeState(of: message.agent) { $0.queued.removeAll { $0.prompt == message.prompt } }
      }
    }

    /// Gives a queued prompt to the agent, also during its turn.
    func deliver(_ prompt: QueuedPrompt, to agent: AgentID) {
      changeState(of: agent) { $0.queued.removeAll { $0.prompt == prompt.prompt } }
      if chats[agent]?.state.turn == nil {
        startTurn(with: prompt.text, images: prompt.images, in: agent)
      } else {
        add(.prompt, prompt.text, images: prompt.images, state: .complete, to: agent)
      }
    }

    func approve(_ message: Approve) throws(Refusal) {
      let request = try close(message.request, in: message.agent)
      let rule = message.always ? request.always.map { " From now on, `\($0)` runs alone." } : nil
      play(
        [
          .activity(.tool, "Ran the command"),
          .reply("The command worked.\(rule ?? "") All **24** checks passed."),
        ], in: message.agent)
    }

    func deny(_ message: Deny) throws(Refusal) {
      _ = try close(message.request, in: message.agent)
      let reason = message.reason.map { " You said: \($0)" } ?? ""
      play([.reply("I did not do it.\(reason) Tell me what to do next.")], in: message.agent)
    }

    func answer(_ message: Answer) throws(Refusal) {
      _ = try close(message.request, in: message.agent)
      let answers = message.answers.map { answer in
        (answer.labels + [answer.text].compactMap(\.self)).joined(separator: ", ")
      }
      add(.notice, "You answered: \(answers.joined(separator: "; "))", to: message.agent)
      play(
        [
          .activity(.reasoning, "Planning with your answer"),
          .reply("Good. I continue with **\(answers.first ?? "it")**."),
        ], in: message.agent)
    }

    func interrupt(_ message: Interrupt) throws(Refusal) {
      let chat = try conversation(of: message.agent)
      guard chat.state.turn == message.turn else {
        throw Refusal(code: .outdated, message: "This turn already ended.")
      }
      turns[message.agent]?.cancel()
      let running = chat.items.filter { $0.state == .running }
      for var item in running {
        item.state = .interrupted
        update(item, in: message.agent)
      }
      add(.notice, "You stopped the agent", to: message.agent)
      changeState(of: message.agent) {
        $0.turn = nil
        $0.turnSince = nil
        $0.requests = []
      }
      setStatus(.idle, of: message.agent)
    }

    func markSeen(_ message: MarkSeen) throws(Refusal) {
      let chat = try conversation(of: message.agent)
      guard chat.state.lastTurn == message.turn else {
        throw Refusal(code: .outdated, message: "The agent has a newer turn.")
      }
      changeState(of: message.agent) { $0.unread = false }
      if agents.first(where: { $0.agent == message.agent })?.status == .done
        || automations.first(where: { $0.chat?.agent == message.agent })?.chat?.status == .done
      {
        setStatus(.idle, of: message.agent)
      }
    }

    func markAutomationSeen(_ message: MarkAutomationSeen) throws(Refusal) {
      guard let index = automations.firstIndex(where: { $0.run == message.run }) else {
        throw Refusal(code: .outdated, message: "This automation run is gone.")
      }
      automations[index].seen = true
      if automations[index].kind == .finding {
        automations.remove(at: index)
      }
      sendAutomations()
    }

    func snooze(_ message: Snooze) throws(Refusal) {
      let index = try index(of: message.agent)
      if let until = message.until, until <= Int(Date.now.timeIntervalSince1970) {
        throw Refusal(code: .outdated, message: "This time is in the past.")
      }
      agents[index].snoozed = true
      agents[index].snoozedUntil = message.until
      agents[index].snoozedUntilWoken = false
      if agents[index].status != .working { agents[index].status = .idle }
      agents[index].reason = nil
      sendAgents()
    }

    func wake(_ message: Wake) throws(Refusal) {
      let index = try index(of: message.agent)
      endSnooze(at: index)
      sendAgents()
    }

    func archive(_ message: Archive) throws(Refusal) {
      let index = try index(of: message.agent)
      let chat = try conversation(of: message.agent)
      guard agents[index].status != .working, chat.state.requests.isEmpty else {
        throw Refusal(code: .rejected, message: "The agent is busy. Stop it first.")
      }
      turns[message.agent]?.cancel()
      let agent = agents.remove(at: index)
      // Chasm deletes an agent that never got a prompt.
      if chat.items.contains(where: { $0.kind == .prompt }) {
        archives[message.agent] = Archived(
          agent: agent, chat: chat, index: index, action: message.action,
          stopsUntil: .now + .seconds(2))
      }
      chats[message.agent] = nil
      sendAgents()
      for server in servers where server.openAgent == message.agent {
        server.push(
          .error(ServerError(code: .unknownAgent, message: "The owner archived this agent.")))
      }
    }

    func unarchive(_ message: Unarchive) throws(Refusal) {
      guard let archived = archives[message.agent] else {
        throw Refusal(code: .unknownAgent, message: "This agent does not exist any more.")
      }
      guard archived.action == message.archive else {
        throw Refusal(code: .outdated, message: "This agent is not in the archive any more.")
      }
      guard ContinuousClock.now >= archived.stopsUntil else {
        throw Refusal(code: .chasmUnavailable, message: "Chasm still stops the agent.")
      }
      archives[message.agent] = nil
      chats[message.agent] = archived.chat
      agents.insert(archived.agent, at: min(archived.index, agents.count))
      sendAgents()
    }

    func rename(_ message: Rename) throws(Refusal) {
      let index = try index(of: message.agent)
      guard message.title.unicodeScalars.count <= 200 else {
        throw Refusal(code: .badMessage, message: "The title is too long.")
      }
      // The first title is the one that the agent gave.
      let agentTitle = agentTitles[message.agent] ?? agents[index].title
      agentTitles[message.agent] = .some(agentTitle)
      agents[index].title = message.title.isEmpty ? agentTitle : message.title
      sendAgents()
    }

    private func index(of agent: AgentID) throws(Refusal) -> Int {
      guard let index = agents.firstIndex(where: { $0.agent == agent }) else {
        throw Refusal(code: .unknownAgent, message: "This agent does not exist any more.")
      }
      return index
    }

    private func endSnooze(at index: Int) {
      agents[index].snoozed = false
      agents[index].snoozedUntil = nil
      agents[index].snoozedUntilWoken = false
      if let request = chats[agents[index].agent]?.state.requests.first {
        agents[index].status = .waiting
        agents[index].reason = request.kind == .approval ? .approval : .question
      }
    }

    func sendAgents() {
      sendToAll(.agents(AgentList(agents: agents)))
    }

    func sendAutomations() {
      sendToAll(.automations(AutomationList(automations: automations)))
    }

    func setAwake(seconds: Int) {
      manualAwakeUntil =
        seconds > 0 ? Date.now.addingTimeInterval(TimeInterval(seconds)) : nil
      sendToAll(.awake(awake))
    }

    private var awake: Awake {
      let activeAgents = agents.count { $0.status == .working || $0.status == .waiting }
      return Awake(
        active: manualAwakeUntil != nil,
        activeAgents: activeAgents,
        manualUntil: manualAwakeUntil.map { Int($0.timeIntervalSince1970) })
    }

    // MARK: - Turns

    func startTurn(with prompt: String, images: [ChatImage]?, in agent: AgentID) {
      add(.prompt, prompt, images: images, state: .complete, to: agent)
      changeState(of: agent) {
        $0.turn = nil
        $0.queueStuck = false
      }
      takeSettings(of: agent, at: [.nextTurn, .turnEnd])
      play(Self.answer(to: prompt), in: agent)
    }

    /// Plays the steps in the running turn, or in a new one.
    private func play(_ steps: [Step], in agent: AgentID) {
      turns[agent]?.cancel()
      changeState(of: agent) { [number = makeNumber()] in
        if $0.turn == nil {
          $0.turn = TurnID(rawValue: "turn-\(number)")
          $0.turnSince = Int(Date.now.timeIntervalSince1970)
        }
        $0.lastTurn = $0.turn
        $0.unread = false
      }
      setStatus(.working, of: agent)
      turns[agent] = Task {
        for step in steps {
          await play(step, in: agent)
          if Task.isCancelled { return }
          if case .ask = step { return }
          takeSteeringPrompts(of: agent)
        }
        finishTurn(of: agent)
      }
    }

    private func play(_ step: Step, in agent: AgentID) async {
      switch step {
      case .activity(let kind, let text):
        var item = add(kind, text, state: .running, detail: true, to: agent)
        try? await Task.sleep(for: .milliseconds(1500))
        guard !Task.isCancelled else { return }
        item.state = .complete
        update(item, in: agent)
        if text.hasPrefix("Edited") { editFiles(of: agent) }
      case .reply(let text):
        var item = add(.reply, "", state: .running, to: agent)
        for word in text.split(separator: " ", omittingEmptySubsequences: false) {
          try? await Task.sleep(for: .milliseconds(100))
          while !isAvailable, !Task.isCancelled {
            try? await Task.sleep(for: .milliseconds(200))
          }
          guard !Task.isCancelled else { return }
          let part = item.text.isEmpty ? String(word) : " \(word)"
          let offset = item.text.utf8.count
          item.text += part
          store(item, in: agent)
          send(
            .chatText(ChatText(agent: agent, item: item.id, offset: offset, text: part)),
            to: agent)
        }
        item.state = .complete
        update(item, in: agent)
      case .ask(let request, let reason):
        changeState(of: agent) { $0.requests.append(request) }
        setStatus(.waiting, reason: reason, of: agent)
      }
    }

    private func takeSteeringPrompts(of agent: AgentID) {
      for prompt in freePrompts(of: agent) where prompt.mode == .steer {
        deliver(prompt, to: agent)
      }
    }

    /// Returns `false` when no queued prompt can go out.
    @discardableResult
    func startNextPrompt(of agent: AgentID) -> Bool {
      guard let next = freePrompts(of: agent).first else { return false }
      changeState(of: agent) { $0.queued.removeAll { $0.prompt == next.prompt } }
      startTurn(with: next.text, images: next.images, in: agent)
      return true
    }

    private func finishTurn(of agent: AgentID) {
      if startNextPrompt(of: agent) { return }
      changeState(of: agent) {
        $0.turn = nil
        $0.turnSince = nil
        $0.unread = true
      }
      takeSettings(of: agent, at: [.turnEnd])
      setStatus(.done, of: agent)
    }

    // MARK: - State

    func makeNumber() -> Int {
      defer { nextNumber += 1 }
      return nextNumber
    }

    func conversation(of agent: AgentID) throws(Refusal) -> Conversation {
      guard let chat = chats[agent] else {
        throw Refusal(code: .unknownAgent, message: "This agent does not exist any more.")
      }
      return chat
    }

    private func close(_ id: RequestID, in agent: AgentID) throws(Refusal) -> OpenRequest {
      let chat = try conversation(of: agent)
      guard let request = chat.state.requests.first(where: { $0.request == id }) else {
        throw Refusal(code: .outdated, message: "This request is not open any more.")
      }
      changeState(of: agent) { $0.requests.removeAll { $0.request == id } }
      return request
    }

    func changeState(of agent: AgentID, _ change: (inout ChatState) -> Void) {
      guard var state = chats[agent]?.state else { return }
      change(&state)
      state.queueNote = queueNote(of: state)
      chats[agent]?.state = state
      send(.chatState(state), to: agent)
      endLostEdit(of: agent)
    }

    func setStatus(
      _ status: AgentStatus, reason: AgentReason? = nil, of agent: AgentID
    ) {
      if let index = agents.firstIndex(where: { $0.agent == agent }) {
        guard agents[index].status != status || agents[index].reason != reason else { return }
        agents[index].status = status
        agents[index].reason = reason
        if status != .waiting { agents[index].openRequest = nil }
        agents[index].since = Int(Date.now.timeIntervalSince1970)
        // An agent that needs the owner wakes.
        if status == .waiting { endSnooze(at: index) }
        sendAgents()
        sendToAll(.awake(awake))
        return
      }
      if let index = automations.firstIndex(where: { $0.chat?.agent == agent }) {
        automations[index].chat?.status = status
        automations[index].chat?.reason = reason
        if status != .waiting { automations[index].chat?.openRequest = nil }
        automations[index].chat?.since = Int(Date.now.timeIntervalSince1970)
        switch status {
        case .waiting: automations[index].kind = .asks
        case .working: automations[index].kind = .working
        case .done, .idle, .unknown: automations[index].kind = .changes
        }
        sendAutomations()
      }
    }

    @discardableResult
    private func add(
      _ kind: ItemKind, _ text: String, images: [ChatImage]? = nil,
      state: ItemState = .complete, detail: Bool = false, to agent: AgentID
    ) -> ChatItem {
      let pos = (chats[agent]?.items.last?.pos ?? 0) + 10
      let item = ChatItem(
        id: ItemID(rawValue: "new-\(makeNumber())"), pos: pos,
        at: Int(Date.now.timeIntervalSince1970), kind: kind, state: state, text: text,
        detail: detail, images: images)
      chats[agent]?.items.append(item)
      send(.chatUpdate(ChatUpdate(agent: agent, items: [item])), to: agent)
      return item
    }

    private func store(_ item: ChatItem, in agent: AgentID) {
      guard let index = chats[agent]?.items.lastIndex(where: { $0.id == item.id }) else { return }
      chats[agent]?.items[index] = item
    }

    private func update(_ item: ChatItem, in agent: AgentID) {
      store(item, in: agent)
      send(.chatUpdate(ChatUpdate(agent: agent, items: [item])), to: agent)
    }
  }
#endif
