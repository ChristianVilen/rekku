#if DEBUG
  import Foundation
  import RekkuProtocol

  /// A chat that is not in the agent list of the demo.
  struct DemoPastChat {
    let chat: PastChatID
    let kind: AgentKind
    let title: String
    let place: String
    let project: String
    let branch: String
    let profile: Profile?
    /// Only for an archived chat.
    var agent: AgentID?
    var canContinue = false
    /// `false` when the answer to `continueChat` does not name the agent.
    var namesAgent = true
    /// `true` when Chasm lost the messages.
    var isLost = false
    let items: [ChatItem]
  }

  // The search, the history, the prompts, and the jumps. Words to try:
  // - "lighthouse": an open chat, far from its end (`longChatAgent`).
  // - "folders": an open chat whose message is gone.
  // - "tomatoes": an archived chat.
  // - "harbour": a long past chat, far from its end. Continue works.
  // - "recipe": a past chat. The answer to **Continue** does not name the agent.
  // - "gauge": a past chat without **Continue**.
  // - "kite": a past chat without a title, and Chasm lost its messages.
  extension DemoMac {
    /// More than one answer for a far jump, as from the real server.
    private static let mostItems = 120
    private static let historyPage = 50
    private static let promptPage = 20

    static func makePastChats() -> [DemoPastChat] {
      [
        DemoPastChat(
          chat: PastChatID(rawValue: "claude:tomatoes"), kind: .claude,
          title: "Plan the tomato bed", place: "garden › tomato-bed", project: "garden",
          branch: "tomato-bed", profile: personalProfile,
          agent: AgentID(rawValue: "a-old-tomatoes"),
          items: pastItems(
            [
              (.prompt, "How many tomatoes fit in a bed of 2 × 4 metres?"),
              (.tool, "Read beds.csv"),
              (
                .reply,
                "**18 tomatoes** fit, in three rows of six:\n\n- 60 cm in a row\n- 80 cm between"
              ),
              (.prompt, "And with basil between them?"),
              (.reply, "Then 15 tomatoes and 12 basil plants fit."),
            ], daysAgo: 3)),
        DemoPastChat(
          chat: PastChatID(rawValue: "claude:trip"), kind: .claude, title: "Plan a trip to Oulu",
          place: "travel-blog › main", project: "travel-blog", branch: "main",
          profile: personalProfile, canContinue: true, items: makeTripItems()),
        DemoPastChat(
          chat: PastChatID(rawValue: "agy:recipe"), kind: .agy, title: "Translate the soup recipe",
          place: "cookbook › soup", project: "cookbook", branch: "soup",
          profile: personalProfile, canContinue: true, namesAgent: false,
          items: pastItems(
            [
              (.prompt, "Translate the recipe of the soup into English."),
              (.reply, "I translated the recipe. One word has no good translation: “ruisleipä” 🍞."),
            ], daysAgo: 12)),
        DemoPastChat(
          chat: PastChatID(rawValue: "claude:gauge"), kind: .claude,
          title: "Compare the two rain gauges", place: "~/old/rain", project: "", branch: "",
          profile: nil,
          items: pastItems(
            [
              (.prompt, "Which rain gauge is wrong?\n\nOne shows 4 mm and the other 9 mm."),
              (.tool, "Read gauge-a.csv"), (.tool, "Read gauge-b.csv"),
              (.reply, "The gauge under the tree is wrong. The leaves keep the rain away."),
            ], daysAgo: 45)),
        DemoPastChat(
          chat: PastChatID(rawValue: "claude:kite"), kind: .claude, title: "", place: "~/tmp",
          project: "", branch: "", profile: nil, isLost: true,
          items: pastItems([(.prompt, "Draw a kite with ASCII letters.")], daysAgo: 200)),
      ]
    }

    private static func pastItems(
      _ items: [(kind: ItemKind, text: String)], daysAgo: Int
    ) -> [ChatItem] {
      let start = Int(Date.now.timeIntervalSince1970) - daysAgo * 86_400
      return items.enumerated().map { index, item in
        ChatItem(
          id: ItemID(rawValue: "past-\(index)"), pos: (index + 1) * 10, at: start + index * 60,
          kind: item.kind, state: .complete, text: item.text)
      }
    }

    /// 480 items. The harbour is in the third day of 120.
    private static func makeTripItems() -> [ChatItem] {
      var items = pastItems(
        (1...120).flatMap { day -> [(kind: ItemKind, text: String)] in
          let place = day == 3 ? "the old harbour" : "place \(day)"
          return [
            (.prompt, "What can we see on day \(day) near \(place)?"),
            (.tool, "Searched the web for day \(day)"),
            (.tool, "Read day-\(day).md"),
            (.reply, "On day \(day), start early. **\(place.capitalized)** is best before noon."),
          ]
        }, daysAgo: 30)
      items[items.count - 1].cut = true
      return items
    }

    // MARK: - Search

    /// The open, the archived, and the past chats, in one form.
    private var allChats: [(result: SearchResult, items: [ChatItem])] {
      let open = (agents + automations.compactMap(\.chat)).compactMap { agent in
        chats[agent.agent].map { (result(of: agent, state: .open, items: $0.items), $0.items) }
      }
      let archived = archives.values.map {
        (result(of: $0.agent, state: .archived, items: $0.chat.items), $0.chat.items)
      }
      let past = pastChats.map { past in
        let result = SearchResult(
          chat: past.chat, kind: past.kind, title: past.title, at: past.items.last?.at ?? 0,
          place: past.place, profile: past.profile, state: past.agent == nil ? .past : .archived,
          agent: past.agent, canContinue: past.canContinue)
        return (result, past.items)
      }
      return open + archived + past
    }

    private func result(
      of agent: Agent, state: PastChatState, items: [ChatItem]
    ) -> SearchResult {
      SearchResult(
        chat: PastChatID(rawValue: "agent:\(agent.agent.rawValue)"), kind: agent.kind,
        title: agent.title ?? "", at: items.last?.at ?? agent.since ?? 0,
        place: "\(agent.project) › \(agent.branch ?? agent.worktree)", profile: agent.profile,
        state: state, agent: agent.agent)
    }

    func search(_ message: Search) throws(Refusal) -> SearchResults {
      searchTries += 1
      if options.failsSearch, searchTries % 2 == 1 {
        throw Refusal(code: .chasmUnavailable, message: "Chasm did not answer in time.")
      }
      let firstSearch = firstSearch ?? .now
      self.firstSearch = firstSearch
      let isIndexing = options.indexesSearch && ContinuousClock.now < firstSearch + .seconds(10)
      let words = SearchWords(message.query)
      let results = allChats.compactMap { chat -> SearchResult? in
        var result = chat.result
        // As long as "Chasm" reads old chats, it does not find them.
        if isIndexing, result.state == .past { return nil }
        guard !words.isEmpty else { return result }
        result.titleMatches = words.matches(in: result.title)
        result.snippet = Self.snippet(of: chat.items, with: words)
        let isTitleFound = words.areAll(in: [result.title, result.place ?? ""])
        return isTitleFound || result.snippet != nil ? result : nil
      }
      let sorted = results.sorted { first, second in
        if words.isEmpty { return first.at > second.at }
        let areFound = [first, second].map { words.areAll(in: [$0.title]) }
        return areFound[0] == areFound[1] ? first.at > second.at : areFound[0]
      }
      return SearchResults(
        re: message.id, results: Array(sorted.prefix(50)), indexing: isIndexing)
    }

    private static func snippet(of items: [ChatItem], with words: SearchWords) -> SearchSnippet? {
      let item = items.last {
        ($0.kind == .prompt || $0.kind == .reply) && words.areAll(in: [$0.text])
      }
      guard let item else { return nil }
      let text = String(item.text.prefix(200))
      return SearchSnippet(
        text: text, matches: words.matches(in: text), by: item.kind == .prompt ? .prompt : .reply,
        message: item.pos, find: [text])
    }

    // MARK: - History, prompts, and jumps

    func loadHistory(_ message: LoadHistory) throws(Refusal) -> History {
      guard let items = allChats.first(where: { $0.result.chat == message.chat })?.items,
        pastChats.first(where: { $0.chat == message.chat })?.isLost != true
      else {
        throw Refusal(code: .unknownChat, message: "Chasm does not have this chat any more.")
      }
      let readable = items.filter { [.prompt, .reply, .tool].contains($0.kind) }
      let page = Self.page(
        of: readable, before: message.before, until: message.until, count: Self.historyPage)
      return History(
        re: message.id,
        items: page.items.map {
          ChatItem(
            id: ItemID(rawValue: String($0.pos)), pos: $0.pos, at: $0.at, kind: $0.kind,
            state: .complete, text: $0.text, cut: $0.cut)
        }, older: page.older)
    }

    /// The items before `before`. They can stop before `until`.
    static func page(
      of items: [ChatItem], before: Int?, until: Int?, count: Int
    ) -> (items: [ChatItem], older: Bool) {
      let candidates = items.filter { $0.pos < before ?? .max }
      let needed = until.map { until in candidates.count { $0.pos >= until } } ?? 0
      let page = candidates.suffix(min(max(needed, count), mostItems))
      return (Array(page), page.count < candidates.count)
    }

    func loadPrompts(_ message: LoadPrompts) throws(Refusal) -> PromptList {
      let prompts = try conversation(of: message.agent).items.filter {
        $0.kind == .prompt && $0.from == nil && $0.pos < message.before ?? .max
      }
      let page = prompts.suffix(Self.promptPage)
      return PromptList(
        re: message.id,
        prompts: page.map {
          SentPrompt(
            item: $0.id, pos: $0.pos, at: $0.at, text: String($0.text.prefix(300)),
            images: $0.images)
        }, older: page.count < prompts.count)
    }

    func findMessage(_ message: FindMessage) throws(Refusal) -> FoundMessage {
      let item = try conversation(of: message.agent).items.first { $0.pos == message.message }
      guard let item, message.agent != Self.onlyAgent else {
        throw Refusal(code: .unknownItem, message: "This message is not in the chat.")
      }
      return FoundMessage(re: message.id, item: item.id, pos: item.pos)
    }

    // MARK: - Actions

    func restoreChat(_ message: RestoreChat) throws(Refusal) {
      try refuseOpen()
      if let archived = archives[message.agent] {
        archives[message.agent] = nil
        chats[message.agent] = archived.chat
        agents.insert(archived.agent, at: min(archived.index, agents.count))
        sendAgents()
        return
      }
      guard let past = pastChats.first(where: { $0.agent == message.agent }) else {
        throw Refusal(code: .unknownAgent, message: "This agent does not exist any more.")
      }
      open(past, as: message.agent, startedBy: nil)
    }

    func continueChat(_ message: ContinueChat) throws(Refusal) {
      try refuseOpen()
      guard let past = pastChats.first(where: { $0.chat == message.chat }) else {
        throw Refusal(code: .unknownChat, message: "Chasm does not have this chat any more.")
      }
      guard past.canContinue else {
        throw Refusal(code: .rejected, message: "The folder of this chat is gone.")
      }
      let agent = AgentID(rawValue: "a-continued-\(makeNumber())")
      if past.namesAgent { openedAgents[message.action] = agent }
      open(past, as: agent, startedBy: message.action)
    }

    private func refuseOpen() throws(Refusal) {
      guard options.refusesOpen, !hasRefusedOpen else { return }
      hasRefusedOpen = true
      throw Refusal(code: .rejected, message: "Chasm could not open the chat.")
    }

    /// The agent comes a moment after the answer, as from the real server.
    private func open(_ past: DemoPastChat, as id: AgentID, startedBy action: ActionID?) {
      Task {
        try? await Task.sleep(for: .seconds(1))
        let agent = Agent(
          agent: id, project: past.project,
          projectId: projects.first { $0.name == past.project }?.project, profile: past.profile,
          worktree: past.branch, branch: past.branch, status: .idle,
          since: Int(Date.now.timeIntervalSince1970), title: past.title, kind: past.kind,
          model: past.kind == .agy ? "Gemini" : "Claude Opus", main: past.branch == "main",
          startedBy: action)
        settings[id] = Self.makeSettings(of: agent)
        chats[id] = Conversation(
          items: past.items, state: ChatState(agent: id, requests: [], queued: []))
        pastChats.removeAll { $0.chat == past.chat }
        agents.append(agent)
        sendAgents()
      }
    }
  }
#endif
