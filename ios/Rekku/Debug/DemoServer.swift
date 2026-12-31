#if DEBUG
  import Foundation
  import RekkuProtocol
  import SwiftUI
  import UIKit
  import os

  private let logger = Logger(subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "demo")

  extension PairedHost {
    static let demo = PairedHost(host: "rekku.demo.ts.net", deviceId: "d3mo0001")
  }

  extension AppModel {
    /// A model backed by a `DemoMac` and an in-memory `HostStore`, for `-demo` and previews.
    static func demo(
      options: DemoMac.Options = .init(), paired: Bool = true, pairingTime: Duration = .zero
    ) -> AppModel {
      let hosts = HostStore(backing: .memory)
      if paired {
        try? hosts.replaceAll(with: .demo, token: "demo")
      }
      let mac = DemoMac(options: options)
      return AppModel(
        hosts: hosts,
        liveActivity: .memory(
          isSupported: UIDevice.current.userInterfaceIdiom == .phone,
          systemEnabled: true),
        makePairingSession: {
          try await Task.sleep(for: pairingTime)
          throw Tailnet.Failure.notRunning
        },
        // A new folder for each start, so that the app loads the images of the demo again.
        imageFiles: ImageFileCache(
          folder: .temporaryDirectory.appending(path: "demo-images-\(UUID().uuidString)")),
        makeTransport: { _, _ in DemoServer(mac: mac) },
        makeImageTransport: { _, _ in DemoImageTransport(mac: mac) })
    }

    /// With the launch argument `-demo`: a model that skips pairing and talks to a `DemoMac`.
    /// For screenshots and UI checks without a Mac.
    ///
    /// - `-demoStallAfter <seconds>`: each socket stops answering after that time, pings
    ///   included, and stays open. A dead socket.
    /// - `-demoOutdatedAfter <seconds>`: Chasm becomes `outdated` after that time. It is
    ///   `connecting` 20 seconds later and `connected` 5 seconds after that.
    /// - `-demoPortsAfter <seconds>`: after each connection, a preview fails for that time, because
    ///   the server does not have the ports yet.
    /// - `-demoLoseAnswers`: the first try of each action runs, but the socket fails before the
    ///   answer. The app must send the action again, and it must not run twice.
    /// - `-demoFailUpload`: the first upload of each image fails.
    /// - `-demoSlowUpload <seconds>`: each upload takes that time. The normal time is 1 second.
    /// - `-demoRefuseStart`: Chasm refuses the first new agent. The next one starts.
    /// - `-demoStopSetup`: the setup of each new worktree stops at `npm install`. **Try again** works.
    /// - `-demoForgetStart`: the new agent does not say which action started it, as after a restart of
    ///   the server. In the main checkout, the app must offer the prompt again after 60 seconds.
    /// - `-demoRemoveWorktree`: Chasm removes each new worktree itself before it has an agent. The app
    ///   must offer the prompt again after a few seconds.
    /// - `-demoFailChanges`: in **Changes**, each second load of the list and each second load of a
    ///   diff fails, starting with the first.
    /// - `-demoRefuseSettings`: Chasm refuses each change of the model, the effort, and the mode.
    /// - `-demoFailModels`: in **New agent**, each second load of the models fails, starting with the
    ///   first.
    /// - `-demoSlowPairing <seconds>`: each pairing takes that time before it fails. It always fails,
    ///   because the demo has no Tailscale.
    /// - `-demoFailContent`: in a chat, each second load of older items, of the content of an item, of
    ///   the messages of a past chat, or of the prompts fails, starting with the first.
    /// - `-demoSlowContent <seconds>`: each load of older items, of the messages of a past chat, and of
    ///   the prompts takes that time, and also each step of a jump. The normal time is 0.4 seconds.
    /// - `-demoNoSearch`: the server is an old one without the search and without the handover.
    /// - `-demoSlowSearch <seconds>`: each search takes that time. The normal time is 0.3 seconds.
    /// - `-demoFailSearch`: each second search fails, starting with the first.
    /// - `-demoIndexSearch`: Chasm still reads old chats in the 10 seconds after the first search. Until
    ///   then, the search does not find the chats of the history.
    /// - `-demoRefuseOpen`: the first **Restore** or **Continue** fails.
    /// - `-demoRefuseHandOver`: the first handover to another kind of agent fails.
    /// - `-demoSlowHandOver <seconds>`: the new agent of a handover comes that time after the answer.
    ///   After 20 seconds, the app must say that it comes later. The normal time is 1 second.
    /// - `-demoLoseHandOver`: each handover runs, but no answer comes. After 60 seconds, the app must
    ///   find the new agent by itself. With a longer `-demoSlowHandOver`, it shows a failure until
    ///   then.
    /// - `-demoOpen <agent>`: opens the chat of this agent at the start, for example `a-oven`.
    /// - `-demoApprovalAfter <seconds>`: how long the agent "Compare the oven logs" (`a-oven`) works
    ///   in its open chat before it asks for an approval. The normal time is 5 seconds.
    /// - `-demoRepeatApprovals`: this agent adds items and asks again and again, and the "Mac"
    ///   answers each request after 2 seconds.
    /// - `-demoMacDraftAfter <seconds>`: the draft of each chat changes on the Mac that time after the
    ///   chat opens. It is a conflict when the phone has a change at that moment.
    /// - `-demoConflict`: each draft and each edit of a queued prompt changes on the Mac just before
    ///   its first save, so that the first change on the phone is always a conflict.
    /// - `-demoMacEdit`: the Mac already edits a queued prompt of "Plan the menu of a week"
    ///   (`a-menu`).
    /// - `-demoPromptGoesAfter <seconds>`: a queued prompt goes out that time after its edit begins.
    /// - `-demoDictation`: dictation "hears" invented words, because the simulator has no speech
    ///   recognition.
    static func demoIfRequested() -> AppModel? {
      let arguments = ProcessInfo.processInfo.arguments
      guard arguments.contains("-demo") else { return nil }
      func seconds(after argument: String) -> Duration? {
        arguments.firstIndex(of: argument)
          .flatMap { arguments.dropFirst($0 + 1).first }
          .flatMap(Double.init)
          .map(Duration.seconds)
      }
      let model = demo(
        options: DemoMac.Options(
          stallAfter: seconds(after: "-demoStallAfter"),
          outdatedAfter: seconds(after: "-demoOutdatedAfter"),
          portsAfter: seconds(after: "-demoPortsAfter") ?? .zero,
          losesAnswers: arguments.contains("-demoLoseAnswers"),
          failsUploads: arguments.contains("-demoFailUpload"),
          uploadTime: seconds(after: "-demoSlowUpload") ?? .seconds(1),
          refusesStart: arguments.contains("-demoRefuseStart"),
          stopsSetup: arguments.contains("-demoStopSetup"),
          forgetsStarts: arguments.contains("-demoForgetStart"),
          removesWorktree: arguments.contains("-demoRemoveWorktree"),
          failsChanges: arguments.contains("-demoFailChanges"),
          refusesSettings: arguments.contains("-demoRefuseSettings"),
          failsModels: arguments.contains("-demoFailModels"),
          approvalAfter: seconds(after: "-demoApprovalAfter") ?? .seconds(5),
          repeatsApprovals: arguments.contains("-demoRepeatApprovals"),
          failsContent: arguments.contains("-demoFailContent"),
          macDraftAfter: seconds(after: "-demoMacDraftAfter"),
          conflicts: arguments.contains("-demoConflict"),
          editsOnMac: arguments.contains("-demoMacEdit"),
          promptGoesAfter: seconds(after: "-demoPromptGoesAfter"),
          hasSearch: !arguments.contains("-demoNoSearch"),
          searchTime: seconds(after: "-demoSlowSearch") ?? .milliseconds(300),
          failsSearch: arguments.contains("-demoFailSearch"),
          indexesSearch: arguments.contains("-demoIndexSearch"),
          contentTime: seconds(after: "-demoSlowContent") ?? .milliseconds(400),
          refusesOpen: arguments.contains("-demoRefuseOpen"),
          refusesHandOver: arguments.contains("-demoRefuseHandOver"),
          losesHandOver: arguments.contains("-demoLoseHandOver"),
          handOverTime: seconds(after: "-demoSlowHandOver") ?? .seconds(1)),
        pairingTime: seconds(after: "-demoSlowPairing") ?? .zero)
      if let index = arguments.firstIndex(of: "-demoOpen"),
        let agent = arguments.dropFirst(index + 1).first
      {
        model.pendingLink = .agent(AgentID(rawValue: agent))
      }
      return model
    }
  }

  /// Runs an `AppModel` backed by a `DemoMac` for the lifetime of a preview.
  struct DemoAppPreview<Content: View>: View {
    @ViewBuilder let content: (AppModel) -> Content

    @State private var model = AppModel.demo()

    var body: some View {
      content(model)
        .task { model.connection?.connect() }
        .onDisappear { model.connection?.disconnect() }
    }
  }

  /// The chat screen of one demo agent.
  struct DemoChatPreview: View {
    let agent: AgentID

    var body: some View {
      DemoAppPreview { model in
        if let connection = model.connection, let actions = model.actions,
          let drafts = model.drafts, let handOver = model.handOver
        {
          NavigationStack {
            ChatScreen(
              agent: agent, connection: connection, actions: actions, drafts: drafts,
              handOver: handOver, onSelect: { _ in })
          }
          .environment(\.imageStore, model.images)
        }
      }
    }
  }

  /// One socket to a `DemoMac`. It answers each request like the real server.
  @MainActor
  final class DemoServer: ServerTransport {
    private let mac: DemoMac
    private let stallTime: ContinuousClock.Instant?
    private let portsTime: ContinuousClock.Instant
    private var inbox: [String] = []
    private var waiter: CheckedContinuation<String, any Error>?
    private var isClosed = false
    /// Pings that wait for a pong that does not come, because the socket stalled.
    private var pings: [CheckedContinuation<Void, any Error>] = []

    /// The agent of the open chat.
    private(set) var openAgent: AgentID?
    /// The `pos` of the oldest item that the phone has.
    private var oldestPos = 0
    private var contentTries = 0
    /// The last `search`. It takes the place of the one before it.
    private var searchNumber = 0

    private static let olderCount = 60

    init(mac: DemoMac) {
      self.mac = mac
      stallTime = mac.options.stallAfter.map { ContinuousClock.now + $0 }
      portsTime = .now + mac.options.portsAfter
    }

    private var isStalled: Bool {
      stallTime.map { ContinuousClock.now >= $0 } ?? false
    }

    // MARK: Transport

    func send(_ text: String) async throws {
      if isClosed { throw URLError(.networkConnectionLost) }
      guard !isStalled else { return }
      let message = try JSONDecoder().decode(ClientMessage.self, from: Data(text.utf8))
      switch message {
      // They have the words of a search.
      case .search: logger.notice("search")
      case .findMessage: logger.notice("findMessage")
      default: logger.notice("\(text.prefix(300), privacy: .public)")
      }
      switch message {
      case .hello:
        push(
          .welcome(
            Welcome(
              server: "demo", hostname: "Demo Mac",
              features: mac.options.hasSearch ? ["search", "handOver"] : nil)))
        mac.connect(self)
      case .openChat(let request):
        openChat(request)
      case .closeChat(let request):
        openAgent = nil
        acknowledge(request.id)
      case .loadOlder(let request):
        // Slow enough to see the progress view.
        try? await Task.sleep(for: mac.options.contentTime)
        if !failsContent(request.id) { loadOlder(request) }
      case .openItem(let request):
        try? await Task.sleep(for: .milliseconds(300))
        if !failsContent(request.id) { openItem(request) }
      case .prompt(let request):
        run(request.action, id: request.id, request, mac.prompt)
      case .queued(let request):
        run(request.action, id: request.id, request, mac.changeQueued)
      case .approve(let request):
        run(request.action, id: request.id, request, mac.approve)
      case .deny(let request):
        run(request.action, id: request.id, request, mac.deny)
      case .answer(let request):
        run(request.action, id: request.id, request, mac.answer)
      case .interrupt(let request):
        run(request.action, id: request.id, request, mac.interrupt)
      case .markSeen(let request):
        run(request.action, id: request.id, request, mac.markSeen)
      case .markAutomationSeen(let request):
        run(request.action, id: request.id, request, mac.markAutomationSeen)
      case .snooze(let request):
        run(request.action, id: request.id, request, mac.snooze)
      case .wake(let request):
        run(request.action, id: request.id, request, mac.wake)
      case .archive(let request):
        run(request.action, id: request.id, request, mac.archive)
      case .unarchive(let request):
        run(request.action, id: request.id, request, mac.unarchive)
      case .rename(let request):
        run(request.action, id: request.id, request, mac.rename)
      case .setModel(let request):
        runSlowly(request.action, id: request.id, request, mac.setModel)
      case .setEffort(let request):
        runSlowly(request.action, id: request.id, request, mac.setEffort)
      case .setMode(let request):
        runSlowly(request.action, id: request.id, request, mac.setMode)
      case .stopTask(let request):
        run(request.action, id: request.id, request, mac.stopTask)
      case .loadModels(let request):
        // A task, so that the answer to a later request can come first. Claude takes longer.
        Task {
          try? await Task.sleep(for: .seconds(request.kind == .claude ? 3 : 1))
          answer(request.id) { () throws(DemoMac.Refusal) in .models(try mac.loadModels(request)) }
        }
      case .newAgent(let request):
        // "Chasm" names the branch. A task, because the other messages must not wait for it.
        Task {
          try? await Task.sleep(for: .seconds(3))
          run(request.action, id: request.id, request, mac.newAgent)
        }
      case .setup(let request):
        run(request.action, id: request.id, request, mac.changeSetup)
      case .openPreview(let request):
        // Slow enough to see the progress view.
        try? await Task.sleep(for: .milliseconds(500))
        guard mac.isAvailable, ContinuousClock.now >= portsTime else {
          refuse(request.id, .chasmUnavailable, "Rekku does not know the dev servers yet.")
          return
        }
        do {
          push(.preview(try mac.openPreview(request)))
          acknowledge(request.id)
        } catch {
          refuse(request.id, error.code, error.message)
        }
      case .loadChanges(let request):
        // A task, so that the answer to a later request can come first.
        Task {
          try? await Task.sleep(for: DemoMac.time(for: request))
          answer(request.id) { () throws(DemoMac.Refusal) in
            .changes(try mac.loadChanges(request))
          }
        }
      case .loadDiff(let request):
        Task {
          try? await Task.sleep(for: .milliseconds(400))
          answer(request.id) { () throws(DemoMac.Refusal) in .diff(try mac.loadDiff(request)) }
        }
      case .setAwake(let request):
        mac.setAwake(seconds: request.seconds)
        acknowledge(request.id)
      case .pushConfig(let request):
        acknowledge(request.id)
      case .appState(let request):
        acknowledge(request.id)
      case .liveActivityConfig(let request):
        acknowledge(request.id)
      case .saveDraft(let request):
        run(request.action, id: request.id, request, mac.saveDraft)
      case .finishEdit(let request):
        run(request.action, id: request.id, request, mac.finishEdit)
      case .cancelEdit(let request):
        run(request.action, id: request.id, request, mac.cancelEdit)
      case .search(let request):
        search(request)
      case .loadHistory(let request):
        answerContent(request.id) { [mac] () throws(DemoMac.Refusal) in
          .history(try mac.loadHistory(request))
        }
      case .loadPrompts(let request):
        answerContent(request.id) { [mac] () throws(DemoMac.Refusal) in
          .prompts(try mac.loadPrompts(request))
        }
      case .findMessage(let request):
        answer(request.id) { () throws(DemoMac.Refusal) in .found(try mac.findMessage(request)) }
      case .restoreChat(let request):
        runSlowly(request.action, id: request.id, request, mac.restoreChat)
      case .continueChat(let request):
        runSlowly(request.action, id: request.id, request, mac.continueChat)
      case .handOver(let request) where mac.options.losesHandOver:
        _ = mac.run(request.action, request, mac.handOver)
      case .handOver(let request):
        runSlowly(request.action, id: request.id, request, mac.handOver)
      }
    }

    func receive() async throws -> String {
      if !inbox.isEmpty { return inbox.removeFirst() }
      if isClosed { throw URLError(.networkConnectionLost) }
      return try await withCheckedThrowingContinuation { waiter = $0 }
    }

    func ping() async throws {
      if isClosed { throw URLError(.networkConnectionLost) }
      guard isStalled else { return }
      try await withCheckedThrowingContinuation { pings.append($0) }
    }

    func close() {
      isClosed = true
      openAgent = nil
      mac.disconnect(self)
      waiter?.resume(throwing: URLError(.networkConnectionLost))
      waiter = nil
      for ping in pings { ping.resume(throwing: URLError(.networkConnectionLost)) }
      pings.removeAll()
    }

    func cancel() {
      close()
    }

    func push(_ message: ServerMessage) {
      guard !isClosed, !isStalled, let data = try? JSONEncoder().encode(message) else { return }
      let text = String(decoding: data, as: UTF8.self)
      if let waiter {
        self.waiter = nil
        waiter.resume(returning: text)
      } else {
        inbox.append(text)
      }
    }

    // MARK: Requests

    private func acknowledge(_ id: Int, rev: Int? = nil, agent: AgentID? = nil) {
      push(.ok(Acknowledgement(re: id, rev: rev, agent: agent)))
    }

    private func refuse(_ id: Int, _ code: ErrorCode, _ message: String) {
      push(.error(ServerError(re: id, code: code, message: message)))
    }

    private func search(_ request: Search) {
      searchNumber += 1
      let number = searchNumber
      Task {
        try? await Task.sleep(for: mac.options.searchTime)
        guard number == searchNumber else {
          refuse(request.id, .outdated, "Another search took its place.")
          return
        }
        answer(request.id) { () throws(DemoMac.Refusal) in .searchResults(try mac.search(request)) }
      }
    }

    /// Slow enough to see the progress view. A task, so that other requests can come first.
    private func answerContent(
      _ id: Int, with makeMessage: @escaping @MainActor () throws(DemoMac.Refusal) -> ServerMessage
    ) {
      Task {
        try? await Task.sleep(for: mac.options.contentTime)
        if !failsContent(id) { answer(id, with: makeMessage) }
      }
    }

    /// Sends the message that a request asks for, and then `ok`.
    private func answer(
      _ id: Int, with makeMessage: () throws(DemoMac.Refusal) -> ServerMessage
    ) {
      guard mac.isAvailable else {
        refuse(id, .chasmUnavailable, "Chasm does not answer.")
        return
      }
      do {
        push(try makeMessage())
        acknowledge(id)
      } catch {
        refuse(id, error.code, error.message)
      }
    }

    /// Runs an action one time and gives a repeated action the same answer.
    private func run<Message>(
      _ action: ActionID, id: Int, _ message: Message,
      _ body: (Message) throws(DemoMac.Refusal) -> Void
    ) {
      let isFirstTry = !mac.hasRun(action)
      let refusal = mac.run(action, message, body)
      if isFirstTry, refusal == nil, mac.options.losesAnswers {
        logger.notice("Losing the answer to \(action.rawValue, privacy: .public)")
        close()
      } else if let refusal {
        refuse(id, refusal.code, refusal.message)
      } else {
        acknowledge(id, rev: mac.savedRevisions[action], agent: mac.openedAgents[action])
      }
    }

    /// Slow enough to see the choice before the answer. A prompt that did not wait for the answer
    /// would come first.
    private func runSlowly<Message: Sendable>(
      _ action: ActionID, id: Int, _ message: Message,
      _ body: @escaping @MainActor (Message) throws(DemoMac.Refusal) -> Void
    ) {
      Task {
        try? await Task.sleep(for: .seconds(1))
        run(action, id: id, message, body)
      }
    }

    private func openChat(_ request: OpenChat) {
      guard mac.isAvailable else {
        refuse(request.id, .chasmUnavailable, "Chasm does not answer.")
        return
      }
      guard let chat = mac.chats[request.agent] else {
        refuse(request.id, .unknownAgent, "This agent does not exist any more.")
        return
      }
      openAgent = request.agent
      let items = Array(chat.items.suffix(request.count))
      oldestPos = items.first?.pos ?? 0
      acknowledge(request.id)
      push(
        .chat(
          Chat(agent: request.agent, items: items, older: items.count < chat.items.count)))
      push(.chatState(chat.state))
      push(.compose(mac.compose(of: request.agent)))
      mac.chatDidOpen(request.agent)
      if let settings = mac.settings[request.agent] { push(.settings(settings)) }
      push(.commands(CommandList(agent: request.agent, commands: DemoMac.makeCommands())))
    }

    /// Refuses the request and returns `true` when `-demoFailContent` asks for it.
    private func failsContent(_ id: Int) -> Bool {
      guard mac.options.failsContent else { return false }
      contentTries += 1
      guard contentTries % 2 == 1 else { return false }
      refuse(id, .chasmUnavailable, "Chasm did not answer in time.")
      return true
    }

    private func loadOlder(_ request: LoadOlder) {
      guard let openAgent, let chat = mac.chats[openAgent] else {
        refuse(request.id, .noOpenChat, "No chat is open.")
        return
      }
      let page = DemoMac.page(
        of: chat.items, before: oldestPos, until: request.until, count: Self.olderCount)
      if let first = page.items.first { oldestPos = first.pos }
      push(.chatOlder(ChatOlder(agent: openAgent, items: page.items, older: page.older)))
      acknowledge(request.id)
    }

    private func openItem(_ request: OpenItem) {
      guard let openAgent, let chat = mac.chats[openAgent] else {
        refuse(request.id, .noOpenChat, "No chat is open.")
        return
      }
      guard let item = chat.items.first(where: { $0.id == request.item }) else {
        refuse(request.id, .unknownItem, "This item does not exist any more.")
        return
      }
      push(
        .itemDetail(
          ItemDetail(
            re: request.id, item: item.id, sections: DemoMac.makeDetail(of: item),
            cut: item.cut)))
      acknowledge(request.id)
    }
  }
#endif
