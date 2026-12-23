import Observation
import RekkuProtocol

/// The model, the effort, and the mode of the agent of a chat. It shows a choice of the owner at
/// once, and goes back to the value of the server when the choice fails.
@MainActor
@Observable
final class AgentSettingsModel {
  /// A setting as the screen shows it.
  struct Shown<Value: Equatable>: Equatable {
    var now: Value?
    var next: Value?
    /// `nil` while the choice is on its way.
    var when: SettingTime?

    /// The value that the owner chose last, or that the agent uses.
    var latest: Value? { next ?? now }
  }

  private struct Choice<Value: Equatable>: Equatable {
    let action: ActionID
    let value: Value
    /// `true` after the server took the choice. Its next `settings` message can come later.
    var isAccepted = false
  }

  /// What the server said last. `nil` until the first `settings` message.
  private(set) var reported: AgentSettings?
  /// While the sheet is open, it shows the failures of the settings. Else the chat does.
  private(set) var isSheetOpen = false

  private var chosenModel: Choice<String>?
  private var chosenEffort: Choice<String>?
  private var chosenMode: Choice<PermissionMode>?

  @ObservationIgnored private let agent: AgentID
  @ObservationIgnored private let actions: ActionOutbox

  /// How long a choice that the server took counts without a `settings` message that has it.
  private static let longestWait: Duration = .seconds(5)

  init(agent: AgentID, actions: ActionOutbox) {
    self.agent = agent
    self.actions = actions
  }

  // MARK: - What the screen shows

  var model: Shown<String> { shown(reported?.model, chosenModel) }
  var effort: Shown<String> { shown(reported?.effort, chosenEffort) }
  var mode: Shown<PermissionMode> { shown(reported?.mode, chosenMode) }

  var models: [AgentModel] { reported?.models ?? [] }
  var modes: [ModeChoice] { reported?.modes ?? [] }

  /// The efforts that the owner can choose. `nil` when the app does not know the model.
  var efforts: [String]? {
    guard var settings = reported else { return nil }
    if let chosenModel { settings.model.next = chosenModel.value }
    return settings.modelOfNextTurn.map { $0.efforts ?? [] }
  }

  /// The name of a model, or the value itself when the agent did not list it.
  func modelName(_ value: String) -> String {
    models.first { $0.model == value }?.name ?? value
  }

  /// `true` while the agent runs everything without asking, or will do so. A choice that the server
  /// did not confirm yet cannot turn it off.
  var isBypassing: Bool {
    reported?.mode.now == .bypass || reported?.mode.next == .bypass
      || chosenMode?.value == .bypass
  }

  private func shown<Value>(
    _ reported: AgentSetting<Value>?, _ choice: Choice<Value>?
  ) -> Shown<Value> {
    let now = reported?.now
    guard let choice, choice.value != reported?.next ?? now else {
      return Shown(
        now: now, next: reported?.next,
        when: reported?.next == nil ? nil : reported?.when ?? .nextTurn)
    }
    return Shown(now: now, next: choice.value == now ? nil : choice.value)
  }

  // MARK: - Choices

  func choose(model: AgentModel) {
    choose(
      model.model, latest: self.model.latest, .setModel(model.model, name: model.name),
      in: \.chosenModel)
  }

  func choose(effort: String) {
    choose(effort, latest: self.effort.latest, .setEffort(effort), in: \.chosenEffort)
  }

  func choose(mode: PermissionMode) {
    choose(mode, latest: self.mode.latest, .setMode(mode), in: \.chosenMode)
  }

  private func choose<Value>(
    _ value: Value, latest: Value?, _ content: ActionContent,
    in choice: ReferenceWritableKeyPath<AgentSettingsModel, Choice<Value>?>
  ) {
    guard value != latest else { return }
    let delivery = actions.send(.agent(agent, content))
    self[keyPath: choice] = Choice(action: delivery.id, value: value)
    Task { [weak self] in
      let worked = await delivery.task.value
      guard let self, self[keyPath: choice]?.action == delivery.id else { return }
      guard worked else {
        self[keyPath: choice] = nil
        return
      }
      self[keyPath: choice]?.isAccepted = true
      forgetReportedChoices()
      try? await Task.sleep(for: Self.longestWait)
      if self[keyPath: choice]?.action == delivery.id { self[keyPath: choice] = nil }
    }
  }

  // MARK: - Failures

  /// The choices that failed, oldest first.
  var failures: [ActionOutbox.Entry] {
    actions.failures(of: agent).filter { $0.action.content?.isSetting == true }
  }

  func sheetDidOpen() {
    isSheetOpen = true
  }

  /// The owner has seen the failures in the sheet, so the chat does not show them again.
  func sheetDidClose() {
    isSheetOpen = false
    for failure in failures { actions.dismiss(failure.id) }
  }

  // MARK: - Messages from the connection

  func receive(_ settings: AgentSettings) {
    if settings != reported { reported = settings }
    forgetReportedChoices()
  }

  /// Forgets the choices that `reported` has. A later change on the Mac must show.
  private func forgetReportedChoices() {
    guard let reported else { return }
    func isDone<Value>(_ choice: Choice<Value>?, _ setting: AgentSetting<Value>) -> Bool {
      choice.map { $0.isAccepted && $0.value == setting.next ?? setting.now } ?? false
    }
    if isDone(chosenModel, reported.model) { chosenModel = nil }
    if isDone(chosenEffort, reported.effort) { chosenEffort = nil }
    if isDone(chosenMode, reported.mode) { chosenMode = nil }
  }
}
