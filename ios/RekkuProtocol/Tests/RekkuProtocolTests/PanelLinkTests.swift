import Foundation
import RekkuProtocol
import Testing

@Suite struct PanelLinkTests {
  @Test func `Agent link survives a round trip`() {
    let link = PanelLink.agent(AgentID(rawValue: "agent 1&x"))

    #expect(link.url.absoluteString == "rekku://agent?id=agent%201%26x")
    #expect(PanelLink(url: link.url) == link)
  }

  @Test func `Agents link survives a round trip`() {
    #expect(PanelLink.agents.url.absoluteString == "rekku://agents")
    #expect(PanelLink(url: PanelLink.agents.url) == .agents)
  }

  @Test func `Agent initializer maps empty IDs to the agents list`() {
    let agent = AgentID(rawValue: "a1")

    #expect(PanelLink(agent: agent) == .agent(agent))
    #expect(PanelLink(agent: AgentID(rawValue: "")) == .agents)
  }

  @Test(arguments: [
    "rekku://pair?host=rekku.example.ts.net&code=abc123",
    "https://agent?id=a",
    "https://example.com/agents",
    "rekku://agent",
    "rekku://agent?id=",
    "rekku://agent?name=a",
    "rekku://agent/extra?id=a",
    "rekku://agents/extra",
    "rekku://unknown",
    "rekku:agents",
  ])
  func `Garbage is not a panel link`(text: String) throws {
    let url = try #require(URL(string: text))

    #expect(PanelLink(url: url) == nil)
  }
}
