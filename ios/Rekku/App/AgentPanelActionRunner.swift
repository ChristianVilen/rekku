import Foundation
import RekkuProtocol

enum AgentPanelActionRunner {
  @MainActor
  static func perform(_ action: AgentPanelAction) async {
    let request: BackgroundActionRequest
    switch action {
    case .approve(let agent, let requestID, let label):
      request = .approve(agent: agent, request: requestID, label: label)
    case .deny(let agent, let requestID, let label):
      request = .deny(agent: agent, request: requestID, label: label)
    }
    await LiveServices.shared.backgroundActions.sendFromLiveActivity(request)
  }
}
