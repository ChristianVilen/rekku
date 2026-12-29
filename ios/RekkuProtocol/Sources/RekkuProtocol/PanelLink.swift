import Foundation

/// A link from the Live Activity panel to a screen of the app. The widget extension makes these
/// links and the app reads them, so both use this one type.
///
/// The pairing link `rekku://pair?host=…&code=…` uses the same URL scheme. The URL host keeps
/// them apart: `pair` is never a panel link.
public enum PanelLink: Hashable, Sendable {
  /// The chat of one agent, for example `rekku://agent?id=a1`.
  case agent(AgentID)
  /// The agent list: `rekku://agents`.
  case agents

  private static let scheme = "rekku"
  private static let agentHost = "agent"
  private static let agentsHost = "agents"
  private static let agentQueryName = "id"

  /// Opens the agent's chat, or the agent list when `agent` is empty (as for a chat-less
  /// automation row).
  public init(agent: AgentID) {
    self = agent.rawValue.isEmpty ? .agents : .agent(agent)
  }

  public init?(url: URL) {
    guard
      let components = URLComponents(url: url, resolvingAgainstBaseURL: false),
      components.scheme?.lowercased() == Self.scheme,
      components.path.isEmpty
    else { return nil }
    switch components.host?.lowercased() {
    case Self.agentsHost:
      self = .agents
    case Self.agentHost:
      guard
        let id = components.queryItems?.first(where: { $0.name == Self.agentQueryName })?.value,
        !id.isEmpty
      else { return nil }
      self = .agent(AgentID(rawValue: id))
    default:
      return nil
    }
  }

  public var url: URL {
    var components = URLComponents()
    components.scheme = Self.scheme
    switch self {
    case .agent(let agent):
      components.host = Self.agentHost
      components.queryItems = [URLQueryItem(name: Self.agentQueryName, value: agent.rawValue)]
    case .agents:
      components.host = Self.agentsHost
    }
    // A scheme, a fixed host, and an encoded query always make a valid URL.
    return components.url!
  }
}
