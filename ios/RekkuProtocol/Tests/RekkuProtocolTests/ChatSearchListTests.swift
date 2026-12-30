import RekkuProtocol
import Testing

@Suite struct ChatSearchListTests {
  private let apples = Agent(
    agent: AgentID(rawValue: "a-apples"), project: "orchard", worktree: "main", branch: "main",
    status: .idle, title: "Count the apples", kind: .claude)
  private let pears = Agent(
    agent: AgentID(rawValue: "a-pears"), project: "orchard", worktree: "pears",
    branch: "harvest-pears", status: .idle, title: "Sort the pears", kind: .claude)

  private func result(
    _ chat: String, _ state: PastChatState, agent: Agent? = nil, text: String? = nil
  ) -> SearchResult {
    SearchResult(
      chat: PastChatID(rawValue: chat), kind: .claude, title: chat, at: 1, state: state,
      agent: agent?.agent, snippet: text.map { SearchSnippet(text: $0, by: .prompt) })
  }

  private func list(_ query: String, _ results: [SearchResult]?) -> ChatSearchList {
    ChatSearchList(query: query, agents: [apples, pears], results: results)
  }

  @Test func `The open chats that match come first, then the past ones`() {
    let archived = result("c-1", .archived)
    let past = result("c-2", .past)
    let found = list("harvest", [archived, past])
    #expect(found.open == [.agent(pears, found: nil)])
    #expect(found.others == [.chat(archived), .chat(past)])
  }

  @Test func `An open chat that the server found too shows once, with the snippet`() {
    let open = result("c-1", .open, agent: pears, text: "the harvest")
    let found = list("harvest", [open])
    #expect(found.open == [.agent(pears, found: open)])
    #expect(found.others.isEmpty)
  }

  @Test func `An open chat that only the server found shows after the ones of the app`() {
    let open = result("c-1", .open, agent: apples, text: "the harvest")
    #expect(
      list("harvest", [open]).open == [.agent(pears, found: nil), .agent(apples, found: open)])
  }

  @Test func `Of two results for one open chat, the best one counts`() {
    let best = result("c-1", .open, agent: apples, text: "one")
    let second = result("c-2", .open, agent: apples, text: "two")
    #expect(list("x", [best, second]).open == [.agent(apples, found: best)])
  }

  /// The answer can be older than the agent list.
  @Test func `An archived chat that is back in the agent list is an open chat`() {
    let restored = result("c-1", .archived, agent: apples)
    #expect(list("x", [restored]).open == [.agent(apples, found: restored)])
  }

  @Test func `An open chat that is not in the agent list yet shows what the server knows`() {
    let new = Agent(
      agent: AgentID(rawValue: "a-new"), project: "", worktree: "", status: .idle, kind: .claude)
    let open = result("c-1", .open, agent: new)
    #expect(list("x", [open]).open == [.chat(open)])
  }

  @Test func `The same chat twice shows once`() {
    let past = result("c-1", .past)
    #expect(list("x", [past, past]).others == [.chat(past)])
  }

  @Test func `An empty search shows the latest chats in the order of the server`() {
    let past = result("c-1", .past)
    let open = result("c-2", .open, agent: pears)
    let found = list("  ", [past, open])
    #expect(found.open.isEmpty)
    #expect(found.others == [.chat(past), .agent(pears, found: open)])
  }

  @Test func `Without an answer, only the open chats show`() {
    #expect(list("harvest", nil).open == [.agent(pears, found: nil)])
    #expect(list("", nil).open == [.agent(apples, found: nil), .agent(pears, found: nil)])
    #expect(list("", nil).others.isEmpty)
  }

  @Test func `A row keeps its identity when the snippet arrives`() {
    let open = result("c-1", .open, agent: pears)
    #expect(list("harvest", nil).open.map(\.id) == list("harvest", [open]).open.map(\.id))
  }
}
