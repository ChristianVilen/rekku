import ActivityKit
import RekkuProtocol

/// The Live Activity panels on this phone. Only the server knows the state of the agents, so the
/// app changes nothing in a panel except the owner's answer on its own row. The next update from
/// the server replaces it.
enum AgentPanels {
  static var shown: [Activity<AgentPanelAttributes>] {
    Activity<AgentPanelAttributes>.activities.filter { $0.activityState == .active }
  }

  /// Shows `answer` in place of the buttons for `request`. With `nil`, the buttons come back.
  static func show(_ answer: PanelAnswer?, to request: RequestID, of agent: AgentID) async {
    for activity in shown {
      let content = activity.content
      var state = content.state
      guard
        let index = state.rows.firstIndex(where: { $0.agent == agent && $0.request == request }),
        state.rows[index].answer != answer
      else { continue }
      state.rows[index].answer = answer
      await activity.update(ActivityContent(state: state, staleDate: content.staleDate))
    }
  }
}
