import Foundation
import RekkuProtocol
import Testing

private func decodeServer(_ json: String) throws -> ServerMessage {
  try JSONDecoder().decode(ServerMessage.self, from: Data(json.utf8))
}

private func encodedObject<T: Encodable>(_ value: T) throws -> [String: Any] {
  let data = try JSONEncoder().encode(value)
  return try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
}

@Suite struct MessageBehaviorTests {
  @Test func `Unknown server type decodes to unknown`() throws {
    let message = try decodeServer(#"{"type":"futureThing","x":1}"#)
    #expect(message == .unknown(type: "futureThing"))
  }

  @Test func `Unknown server message cannot be encoded`() {
    #expect(throws: EncodingError.self) {
      try JSONEncoder().encode(ServerMessage.unknown(type: "futureThing"))
    }
  }

  @Test func `Unknown fields are ignored`() throws {
    let message = try decodeServer(#"{"type":"ok","re":9,"extra":{"a":[1]}}"#)
    #expect(message == .ok(Acknowledgement(re: 9)))
  }

  @Test func `Unknown client type throws`() {
    #expect(throws: DecodingError.self) {
      try JSONDecoder().decode(ClientMessage.self, from: Data(#"{"type":"nope"}"#.utf8))
    }
  }

  /// The unknown values are "x1", "x2", and so on.
  @Test(arguments: [
    (
      #"{"type":"agents","agents":[{"agent":"a","project":"p","worktree":"w","status":"x1","reason":"x2","kind":"x3"}]}"#,
      3
    ),
    (
      #"{"type":"chat","agent":"a","items":[{"id":"i","pos":1,"at":2,"kind":"x1","state":"x2","text":"t"}],"older":false}"#,
      2
    ),
    (#"{"type":"itemDetail","re":1,"item":"i","sections":[{"format":"x1","text":"t"}]}"#, 1),
    (
      #"{"type":"chatState","agent":"a","requests":[{"request":"r","kind":"x1","title":"t"}],"queued":[{"prompt":"p","text":"t","mode":"x2","state":"x3"}]}"#,
      3
    ),
    (#"{"type":"chasm","state":"x1"}"#, 1),
    (#"{"type":"projects","projects":[{"project":"p","name":"n","kind":"x1"}]}"#, 1),
    (
      #"{"type":"setups","setups":[{"setup":"s","attempt":"t","project":"p","state":"x1"}]}"#, 1
    ),
    (
      #"{"type":"usage","plans":[{"kind":"x1","at":1,"windows":[{"span":"x2","used":3,"ends":4}]}]}"#,
      2
    ),
    (#"{"type":"changes","re":1,"files":[{"path":"a","change":"x1"}]}"#, 1),
    (#"{"type":"diff","re":1,"state":"x1"}"#, 1),
    (
      #"{"type":"chatState","agent":"a","requests":[],"queued":[],"tasks":[{"task":"t","kind":"x1","title":"t"}]}"#,
      1
    ),
    (
      #"{"type":"settings","agent":"a","model":{},"effort":{"now":"low","next":"high","when":"x1"},"mode":{"now":"x2"},"models":[],"modes":[{"mode":"x3"}]}"#,
      3
    ),
    (
      #"{"type":"automations","automations":[{"automation":"a","name":"n","project":"p","kind":"x1","summary":"s"}]}"#,
      1
    ),
    (
      #"{"type":"searchResults","re":1,"results":[{"chat":"c","kind":"x1","title":"t","at":1,"state":"x2","snippet":{"text":"t","by":"x3"}}]}"#,
      3
    ),
  ])
  func `Unknown values decode as unknown and keep their raw values`(json: String, count: Int)
    throws
  {
    let message = try decodeServer(json)
    for value in 1...count {
      #expect(String(reflecting: message).contains(#"unknown("x\#(value)")"#))
    }
    #expect(try jsonValue(JSONEncoder().encode(message)) == jsonValue(Data(json.utf8)))
  }

  @Test func `An unknown scope keeps its raw value`() throws {
    let json = #"{"type":"loadChanges","id":1,"agent":"a","scope":"x1"}"#
    let message = try JSONDecoder().decode(ClientMessage.self, from: Data(json.utf8))
    #expect(
      message
        == .loadChanges(
          LoadChanges(id: 1, agent: AgentID(rawValue: "a"), scope: .unknown("x1"))))
    #expect(try jsonValue(JSONEncoder().encode(message)) == jsonValue(Data(json.utf8)))
  }

  @Test func `Panel row keeps unknown status and reason raw values`() throws {
    let json =
      #"{"waiting":1,"working":0,"done":0,"rows":[{"agent":"a1","project":"p","branch":"b","status":"x1","reason":"x2"}],"more":0}"#
    let state = try JSONDecoder().decode(PanelState.self, from: Data(json.utf8))
    #expect(String(reflecting: state).contains(#"unknown("x1")"#))
    #expect(String(reflecting: state).contains(#"unknown("x2")"#))
    #expect(try jsonValue(JSONEncoder().encode(state)) == jsonValue(Data(json.utf8)))
  }

  /// The app sends the turn, the path, and the old path of the list back for a diff.
  @Test func `The changes have what a diff needs`() throws {
    let decoder = JSONDecoder()
    guard
      case .changes(let changes) = try decoder.decode(
        ServerMessage.self, from: loadFixture("changes")),
      case .loadDiff(let request) = try decoder.decode(
        ClientMessage.self, from: loadFixture("load_diff_turn"))
    else {
      Issue.record("Not the messages of the changes")
      return
    }
    let file = try #require(changes.files.first { $0.path == request.path })
    #expect(file.change == .renamed)
    #expect(file.oldPath == request.oldPath)
    #expect(changes.turns?.first?.turn == request.turn)
    #expect(changes.more == 3)
  }

  /// The efforts that the owner can choose are those of this model.
  @Test func `The next turn uses the chosen model, else the one of now, else the default`() throws {
    guard
      case .settings(var settings) = try JSONDecoder().decode(
        ServerMessage.self, from: loadFixture("settings"))
    else {
      Issue.record("Not a settings message")
      return
    }
    #expect(settings.modelOfNextTurn?.model == "sonnet")
    settings.model.next = nil
    #expect(settings.modelOfNextTurn?.model == "opus")
    settings.model.now = "haiku"
    #expect(settings.modelOfNextTurn?.model == "haiku")
    #expect(settings.modelOfNextTurn?.efforts == nil)
    settings.model.now = nil
    #expect(settings.modelOfNextTurn?.model == "opus")
    // The app does not know the efforts of a model that is not in the list.
    settings.model.now = "claude-next"
    #expect(settings.modelOfNextTurn == nil)
  }

  @Test func `A task without the flag cannot be stopped`() throws {
    guard
      case .chatState(let state) = try JSONDecoder().decode(
        ServerMessage.self, from: loadFixture("chat_state_tasks"))
    else {
      Issue.record("Not a chatState message")
      return
    }
    let tasks = try #require(state.tasks)
    #expect(tasks.map(\.canStop) == [true, true, false])
    #expect(tasks.first?.sinceDate == Date(timeIntervalSince1970: 1_796_886_000))
    #expect(tasks.last?.sinceDate == nil)
  }

  /// The app sends the chat, the message, and the texts of a result back to find the message.
  @Test func `A search result has what the search for its message needs`() throws {
    let decoder = JSONDecoder()
    guard
      case .searchResults(let found) = try decoder.decode(
        ServerMessage.self, from: loadFixture("search_results")),
      case .findMessage(let request) = try decoder.decode(
        ClientMessage.self, from: loadFixture("find_message"))
    else {
      Issue.record("Not the messages of a search")
      return
    }
    #expect(found.indexing)
    #expect(found.results.map(\.state) == [.open, .archived, .past])
    #expect(found.results.map(\.canContinue) == [false, false, true])
    let result = try #require(found.results.first)
    #expect(result.titleMatches == [TextMatch(start: 8, end: 15)])
    #expect(result.agent == request.agent)
    #expect(result.chat == request.chat)
    let snippet = try #require(result.snippet)
    #expect(snippet.by == .prompt)
    #expect(snippet.message == request.message)
    #expect(request.message == 117_760_720_896_000_003)
    #expect(snippet.find == request.find)
  }

  @Test func `A server without the list of features has no search`() throws {
    let old = try JSONDecoder().decode(Welcome.self, from: loadFixture("welcome"))
    #expect(!old.hasSearch)
    let new = try JSONDecoder().decode(Welcome.self, from: loadFixture("welcome_features"))
    #expect(new.hasSearch)
  }

  @Test func `A server without the list of features has no hand over`() throws {
    let old = try JSONDecoder().decode(Welcome.self, from: loadFixture("welcome"))
    #expect(!old.hasHandOver)
    let new = try JSONDecoder().decode(Welcome.self, from: loadFixture("welcome_features"))
    #expect(new.hasHandOver)
  }

  @Test func `Unknown error code decodes`() throws {
    let error = try decodeServer(#"{"type":"error","code":"new_code","message":"m"}"#)
    #expect(
      error == .error(ServerError(code: ErrorCode(rawValue: "new_code"), message: "m")))
  }

  @Test func `An agent has its previews, with or without a command`() throws {
    guard
      case .agents(let list) = try JSONDecoder().decode(
        ServerMessage.self, from: loadFixture("agents"))
    else {
      Issue.record("Not an agents message")
      return
    }
    #expect(
      list.agents.first?.previews
        == [DevServer(port: 5173, command: "npm run dev"), DevServer(port: 6006)])
    #expect(list.agents.last?.previews == nil)
  }

  /// The app compares with this code, and no fixture has it.
  @Test func `The code of an unknown preview is that of the protocol`() throws {
    let error = try decodeServer(#"{"type":"error","re":1,"code":"unknown_preview","message":"m"}"#)
    #expect(error == .error(ServerError(re: 1, code: .unknownPreview, message: "m")))
  }

  /// The app opens the chat of the agent that it started, and shows its setup.
  @Test func `The action of a new agent names its agent and its setup`() throws {
    let decoder = JSONDecoder()
    guard
      case .newAgent(let request) = try decoder.decode(
        ClientMessage.self, from: loadFixture("new_agent")),
      case .agents(let list) = try decoder.decode(
        ServerMessage.self, from: loadFixture("agents")),
      case .setups(let setups) = try decoder.decode(
        ServerMessage.self, from: loadFixture("setups"))
    else {
      Issue.record("Not the messages of a new agent")
      return
    }
    let agent = try #require(list.agents.first { $0.startedBy == request.action })
    #expect(agent.reason == .setupStopped)
    let setup = try #require(setups.setups.first { $0.setup.rawValue == request.action.rawValue })
    #expect(setup.agent == agent.agent)
    #expect(setup.state == .stopped)
    #expect(setup.canSkip)
  }

  @Test func `A project without the flag takes no worktrees`() throws {
    guard
      case .projects(let list) = try JSONDecoder().decode(
        ServerMessage.self, from: loadFixture("projects"))
    else {
      Issue.record("Not a projects message")
      return
    }
    #expect(list.projects.map(\.worktrees) == [true, true, false])
    #expect(list.projects.map(\.kind) == [.claude, .agy, nil])
  }

  @Test func `The project of an agent is in the list of projects`() throws {
    let decoder = JSONDecoder()
    guard
      case .agents(let list) = try decoder.decode(
        ServerMessage.self, from: loadFixture("agents")),
      case .projects(let projects) = try decoder.decode(
        ServerMessage.self, from: loadFixture("projects"))
    else {
      Issue.record("Not the messages of the lists")
      return
    }
    let names = Dictionary(uniqueKeysWithValues: projects.projects.map { ($0.project, $0.name) })
    for agent in list.agents {
      #expect(names[try #require(agent.projectId)] == agent.project)
    }
  }

  @Test func `The usage has the windows of each plan`() throws {
    guard
      case .usage(let usage) = try JSONDecoder().decode(
        ServerMessage.self, from: loadFixture("usage"))
    else {
      Issue.record("Not a usage message")
      return
    }
    #expect(usage.plans.map(\.kind) == [.claude, .agy])
    #expect(usage.plans[0].windows.map(\.span) == [.fiveHours, .sevenDays])
    #expect(usage.plans[0].windows.map(\.used) == [42, 104])
    #expect(usage.plans[0].windows[0].group == nil)
    #expect(usage.plans[1].atDate == Date(timeIntervalSince1970: 1_796_886_000))
    let window = try #require(usage.plans[1].windows.first)
    #expect(window.group == "Gemini Models")
    #expect(window.endsDate == Date(timeIntervalSince1970: 1_796_904_000))
  }

  @Test func `The code of an unknown project is that of the protocol`() throws {
    let error = try decodeServer(#"{"type":"error","re":1,"code":"unknown_project","message":"m"}"#)
    #expect(error == .error(ServerError(re: 1, code: .unknownProject, message: "m")))
  }

  @Test func `Absent optional fields and false flags stay absent`() throws {
    let error = try encodedObject(ServerError(code: .badMessage, message: "m"))
    #expect(error["re"] == nil)

    let agent = Agent(
      agent: AgentID(rawValue: "a"), project: "p", worktree: "w", status: .idle, kind: .claude)
    #expect(
      Set(try encodedObject(agent).keys) == ["agent", "project", "worktree", "status", "kind"])

    let item = ChatItem(
      id: ItemID(rawValue: "i"), pos: 1, at: 2, kind: .reply, state: .running, text: "")
    #expect(Set(try encodedObject(item).keys) == ["id", "pos", "at", "kind", "state", "text"])

    let approve = try encodedObject(
      ClientMessage.approve(
        Approve(
          id: 1, action: ActionID(rawValue: "x"), agent: AgentID(rawValue: "a"),
          request: RequestID(rawValue: "r"))))
    #expect(Set(approve.keys) == ["type", "id", "action", "agent", "request"])

    let prompt = try encodedObject(
      ClientMessage.prompt(
        Prompt(
          id: 1, action: ActionID(rawValue: "x"), agent: AgentID(rawValue: "a"), text: "t",
          mode: .steer)))
    #expect(Set(prompt.keys) == ["type", "id", "action", "agent", "text", "mode"])

    let queued = try encodedObject(
      QueuedPrompt(prompt: ActionID(rawValue: "x"), text: "t", mode: .queue, state: .queued))
    #expect(Set(queued.keys) == ["prompt", "text", "mode", "state"])

    let state = try encodedObject(
      ChatState(agent: AgentID(rawValue: "a"), requests: [], queued: []))
    #expect(Set(state.keys) == ["agent", "requests", "queued"])

    let newAgent = try encodedObject(
      ClientMessage.newAgent(
        NewAgent(
          id: 1, action: ActionID(rawValue: "x"), project: ProjectID(rawValue: "p"),
          kind: .claude, place: .main)))
    #expect(Set(newAgent.keys) == ["type", "id", "action", "project", "kind", "place"])

    let project = try encodedObject(Project(project: ProjectID(rawValue: "p"), name: "n"))
    #expect(Set(project.keys) == ["project", "name"])

    let setup = try encodedObject(
      Setup(
        setup: SetupID(rawValue: "s"), attempt: AttemptID(rawValue: "t"), project: "p",
        state: .running))
    #expect(Set(setup.keys) == ["setup", "attempt", "project", "state"])

    let model = try encodedObject(AgentModel(model: "m", name: "n"))
    #expect(Set(model.keys) == ["model", "name"])

    let task = try encodedObject(
      RunningTask(task: TaskID(rawValue: "t"), kind: .command, title: "t"))
    #expect(Set(task.keys) == ["task", "kind", "title"])

    let question = try encodedObject(Question(question: "q", options: []))
    #expect(Set(question.keys) == ["question", "options"])

    let awake = try encodedObject(Awake(active: false, activeAgents: 0))
    #expect(awake["manualUntil"] == nil)

    let pushConfig = try encodedObject(
      ClientMessage.pushConfig(PushConfig(id: 1, notifyAlways: false, notifyDone: true)))
    #expect(pushConfig["token"] == nil)
    #expect(pushConfig["sandbox"] == nil)

    let panelUnreported = try encodedObject(
      ClientMessage.liveActivityConfig(LiveActivityConfig(id: 1, enabled: true)))
    #expect(panelUnreported["panelShown"] == nil)

    let panelHidden = try encodedObject(
      ClientMessage.liveActivityConfig(
        LiveActivityConfig(id: 1, enabled: true, panelShown: false)))
    #expect(panelHidden["panelShown"] as? Bool == false)

    let automation = try encodedObject(
      AutomationRun(
        automation: AutomationID(rawValue: "a"), name: "n", project: "p", kind: .working,
        summary: "s"))
    #expect(Set(automation.keys) == ["automation", "name", "project", "kind", "summary"])

    let usageLimit = try encodedObject(UsageLimit())
    #expect(usageLimit.isEmpty)

    let welcome = try encodedObject(Welcome(server: "s", hostname: "h"))
    #expect(Set(welcome.keys) == ["protocol", "server", "hostname"])

    let ok = try encodedObject(Acknowledgement(re: 1))
    #expect(Set(ok.keys) == ["re"])

    let older = try encodedObject(ClientMessage.loadOlder(LoadOlder(id: 1)))
    #expect(Set(older.keys) == ["type", "id"])

    let history = try encodedObject(
      ClientMessage.loadHistory(LoadHistory(id: 1, chat: PastChatID(rawValue: "c"))))
    #expect(Set(history.keys) == ["type", "id", "chat"])

    let result = try encodedObject(
      SearchResult(
        chat: PastChatID(rawValue: "c"), kind: .claude, title: "t", at: 1, state: .past))
    #expect(Set(result.keys) == ["chat", "kind", "title", "at", "state"])

    let toolImage = try encodedObject(
      ChatImage(image: ImageID(rawValue: "abc"), width: 100, height: 200))
    #expect(Set(toolImage.keys) == ["image", "width", "height"])
  }

  @Test func `Tool images decode without type or bytes`() throws {
    guard
      case .chatUpdate(let update) = try JSONDecoder().decode(
        ServerMessage.self, from: loadFixture("chat_tool_images"))
    else {
      Issue.record("Not a chatUpdate message")
      return
    }
    let image = try #require(update.items.first?.images?.first)
    #expect(image.type == nil)
    #expect(image.bytes == nil)
    #expect(image.width == 1176)
    #expect(image.height == 1568)
  }

  @Test func `Automation run id prefers run over automation`() {
    let withRun = AutomationRun(
      automation: AutomationID(rawValue: "auto-1"), run: AutomationRunID(rawValue: "run-1"),
      name: "Nightly", project: "orchard", kind: .asks, summary: "Waiting")
    #expect(withRun.id == "run-1")

    let withoutRun = AutomationRun(
      automation: AutomationID(rawValue: "auto-2"), name: "Lint", project: "orchard",
      kind: .working, summary: "Running")
    #expect(withoutRun.id == "auto-2")
  }

  @Test func `Times convert to dates`() {
    let date = Date(timeIntervalSince1970: 1_796_886_808)
    let agent = Agent(
      agent: AgentID(rawValue: "a"), project: "p", worktree: "w", status: .done,
      since: 1_796_886_808, kind: .claude)
    #expect(agent.sinceDate == date)
    #expect(agent.snoozedUntilDate == nil)

    let snoozed = Agent(
      agent: AgentID(rawValue: "a"), project: "p", worktree: "w", status: .idle, kind: .claude,
      snoozed: true, snoozedUntil: 1_796_886_808)
    #expect(snoozed.snoozedUntilDate == date)

    let awake = Awake(active: true, activeAgents: 0, manualUntil: 1_796_886_808)
    #expect(awake.manualUntilDate == date)
    #expect(Awake(active: false, activeAgents: 0).manualUntilDate == nil)

    let limit = UsageLimit(resetsAt: 1_796_886_808, continues: true)
    #expect(limit.resetsAtDate == date)
    #expect(UsageLimit().resetsAtDate == nil)

    let run = AutomationRun(
      automation: AutomationID(rawValue: "a"), name: "n", project: "p", kind: .finding,
      summary: "s", at: 1_796_886_808)
    #expect(run.atDate == date)
    #expect(
      AutomationRun(
        automation: AutomationID(rawValue: "a"), name: "n", project: "p", kind: .working,
        summary: "s"
      ).atDate == nil)

    let panel = PanelState(
      waiting: 0, working: 0, done: 0, rows: [], more: 0, awakeUntil: 1_796_886_808)
    #expect(panel.awakeUntilDate == date)
    #expect(PanelState(waiting: 0, working: 0, done: 0, rows: [], more: 0).awakeUntilDate == nil)
  }

  @Test func `Panel state decodes payload without optional fields and omits absent ones`() throws {
    let legacy = Data(
      #"{"waiting":1,"working":0,"done":0,"rows":[{"agent":"a1","project":"p","branch":"b","status":"waiting"}],"more":0}"#
        .utf8)
    let state = try JSONDecoder().decode(PanelState.self, from: legacy)
    #expect(
      state
        == PanelState(
          waiting: 1, working: 0, done: 0,
          rows: [
            PanelRow(
              agent: AgentID(rawValue: "a1"), project: "p", branch: "b", status: .waiting)
          ],
          more: 0))
    let reencoded = try JSONEncoder().encode(state)
    #expect(try jsonValue(reencoded) == jsonValue(legacy))
  }

  @Test func `Panel row omits a nil answer and round-trips each answer`() throws {
    let base = PanelRow(
      agent: AgentID(rawValue: "a1"), project: "p", branch: "b", status: .waiting,
      request: RequestID(rawValue: "r1"))
    let encodedBase = try encodedObject(base)
    #expect(encodedBase["answer"] == nil)

    for answer in [PanelAnswer.allowing, .denying, .allowed, .denied, .alreadyHandled] {
      var row = base
      row.answer = answer
      let data = try JSONEncoder().encode(row)
      let decoded = try JSONDecoder().decode(PanelRow.self, from: data)
      #expect(decoded == row)
      #expect(decoded.answer == answer)
    }
  }

  @Test func `Panel row decodes the content of an app that wrote pendingAction`() throws {
    let old = Data(
      #"{"agent":"a1","project":"p","branch":"b","status":"waiting","request":"r1","pendingAction":"allowing"}"#
        .utf8)
    let row = try JSONDecoder().decode(PanelRow.self, from: old)
    #expect(row.request == RequestID(rawValue: "r1"))
    #expect(row.answer == nil)
  }
}
