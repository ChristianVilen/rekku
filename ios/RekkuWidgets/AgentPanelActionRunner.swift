enum AgentPanelActionRunner {
  // iOS runs LiveActivityIntent in the host app process, not in the widget extension.
  @MainActor
  static func perform(_ action: AgentPanelAction) async {}
}
