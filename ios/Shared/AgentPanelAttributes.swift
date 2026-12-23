import ActivityKit
import RekkuProtocol

/// The Live Activity panel for all agents. The server starts it with a push-to-start push that
/// names this type in `attributes-type` with `"attributes": {}`, so keep the name and add no
/// stored properties without a change on the server.
struct AgentPanelAttributes: ActivityAttributes {
  typealias ContentState = PanelState
}
