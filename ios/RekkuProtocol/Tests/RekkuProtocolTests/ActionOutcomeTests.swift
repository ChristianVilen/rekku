import Foundation
import RekkuProtocol
import Testing

@Suite struct ActionOutcomeTests {
  @Test(arguments: [
    (ErrorCode.chasmUnavailable, ActionOutcome.tryAgain),
    (.outdated, .outdated("Why.")),
    (.rejected, .failed("Why.")),
    (.draftConflict, .failed("Why.")),
    (.badMessage, .failed("Why.")),
    (.unknownAgent, .failed("Why.")),
    (.serverError, .failed("Why.")),
    (ErrorCode(rawValue: "future_code"), .failed("Why.")),
  ])
  func `A refusal gives the same outcome over both transports`(
    code: ErrorCode, expected: ActionOutcome
  ) throws {
    #expect(ActionOutcome(refusal: code, message: "Why.") == expected)
    let body = try JSONEncoder().encode(ActionError(code: code, message: "Why."))
    #expect(ActionOutcome(status: 422, body: body) == expected)
  }

  @Test func `A success needs no body`() {
    #expect(ActionOutcome(status: 204, body: Data()) == .done)
  }

  @Test(arguments: [429, 502, 503, 504])
  func `A busy server without a readable body gets the action again`(status: Int) {
    #expect(ActionOutcome(status: status, body: Data("busy".utf8)) == .tryAgain)
  }

  @Test(arguments: [302, 401, 403, 404, 500])
  func `Another status without a readable body is final`(status: Int) {
    guard case .failed(let message) = ActionOutcome(status: status, body: Data("no".utf8)) else {
      Issue.record("HTTP \(status) must fail")
      return
    }
    #expect(!message.isEmpty)
  }
}
