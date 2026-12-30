import RekkuProtocol

enum AgentPanelActionRunner {
  @MainActor
  static func perform(_ action: AgentPanelAction) async {
    guard !action.agent.rawValue.isEmpty, !action.request.rawValue.isEmpty else { return }
    let content: ActionContent =
      switch action.answer {
      case .allow: .approve(request: action.request, always: false)
      case .deny: .deny(request: action.request, reason: nil)
      }
    await LiveServices.shared.backgroundActions.send(
      BackgroundActionRequest(content, for: action.agent, label: action.label))
  }
}
