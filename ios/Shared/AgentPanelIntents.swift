import AppIntents
import Foundation
import RekkuProtocol

/// What a button of the panel asks for.
struct AgentPanelAction: Sendable {
  enum Answer: Sendable { case allow, deny }

  let answer: Answer
  let agent: AgentID
  let request: RequestID
  let label: String

  init(_ answer: Answer, agent: String, request: String, label: String) {
    self.answer = answer
    self.agent = AgentID(rawValue: agent)
    self.request = RequestID(rawValue: request)
    self.label = label
  }
}

// The two intents repeat their properties, because the build reads the metadata of an intent from
// the source of its own type.

struct ApproveRequestIntent: LiveActivityIntent {
  static let title: LocalizedStringResource = "Allow Request"
  static let openAppWhenRun: Bool = false
  static let isDiscoverable: Bool = false
  static let authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication

  @Parameter(title: "Agent")
  var agent: String

  @Parameter(title: "Request")
  var request: String

  @Parameter(title: "Label")
  var label: String

  init() {}

  init(agent: AgentID, request: RequestID, label: String) {
    self.agent = agent.rawValue
    self.request = request.rawValue
    self.label = label
  }

  func perform() async throws -> some IntentResult {
    await AgentPanelActionRunner.perform(
      AgentPanelAction(.allow, agent: agent, request: request, label: label))
    return .result()
  }
}

struct DenyRequestIntent: LiveActivityIntent {
  static let title: LocalizedStringResource = "Deny Request"
  static let openAppWhenRun: Bool = false
  static let isDiscoverable: Bool = false
  static let authenticationPolicy: IntentAuthenticationPolicy = .requiresLocalDeviceAuthentication

  @Parameter(title: "Agent")
  var agent: String

  @Parameter(title: "Request")
  var request: String

  @Parameter(title: "Label")
  var label: String

  init() {}

  init(agent: AgentID, request: RequestID, label: String) {
    self.agent = agent.rawValue
    self.request = request.rawValue
    self.label = label
  }

  func perform() async throws -> some IntentResult {
    await AgentPanelActionRunner.perform(
      AgentPanelAction(.deny, agent: agent, request: request, label: label))
    return .result()
  }
}
