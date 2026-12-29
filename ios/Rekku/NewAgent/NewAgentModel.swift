import Foundation
import Observation
import RekkuProtocol

/// The sheet **New agent**, and what follows a start: the settings and the first prompt in the main
/// checkout, and the chat that opens. It belongs to the paired Mac and not to the sheet, so the
/// draft stays when the sheet closes, and a start goes on.
@MainActor
@Observable
final class NewAgentModel {
  /// An agent that Chasm starts, but that is not in the agent list yet.
  struct Start: Identifiable, Equatable {
    let id: ActionID
    let request: NewAgentRequest
    /// `false` after the owner went on with something else.
    fileprivate(set) var opensChat = true
    /// `true` when the agent did not appear in time. The agent list then offers to take the prompt
    /// back. When the agent appears after all, the prompt still goes out.
    fileprivate(set) var isLate = false
  }

  /// The program of a new agent. Each has its own models.
  struct Program: Hashable {
    let project: ProjectID
    let kind: AgentKind
  }

  /// The models of a program, as far as the app has them.
  struct Catalog: Equatable {
    var models: [AgentModel] = []
    var isLoading = false
    var problem: String?
  }

  /// The model and the effort that the owner chose. `nil` for the default.
  private struct ModelChoice {
    let program: Program
    var model: AgentModel?
    var effort: String?
  }

  /// Why a start failed, scoped to its project.
  struct StartProblem: Equatable {
    let project: ProjectID
    let message: String
  }

  /// The first prompt.
  let draft: ChatDraft
  /// The project that opened the sheet.
  private(set) var chosenProject: ProjectID?
  /// The choices of the owner. `nil` while the default counts.
  var chosenKind: AgentKind?
  var chosenPlace: AgentPlace?
  /// Counts only for its own program, so a change of the project or the kind brings back the default.
  private var modelChoice: ModelChoice?
  private var catalogs: [Program: Catalog] = [:]

  /// The start that Chasm did not take yet.
  private(set) var sending: Start?
  /// Why the last start failed. The draft still has its prompt.
  private(set) var problem: StartProblem?
  /// The starts that Chasm took, oldest first, until their agents are in the list.
  private(set) var starts: [Start] = []
  /// A new agent whose chat must open. The screen opens it and then resets this.
  var agentToOpen: AgentID?
  /// While the sheet is open, it shows `problem`. Else the agent list does.
  private(set) var isSheetOpen = false

  @ObservationIgnored private let connection: ServerConnection
  @ObservationIgnored private let outbox: ActionOutbox
  /// The seconds with a connection in which the agent can still appear.
  @ObservationIgnored private var secondsLeft: [ActionID: Int] = [:]
  @ObservationIgnored private var lastSetupStates: [ActionID: SetupState] = [:]
  @ObservationIgnored private var clock: Task<Void, Never>?

  private static let longestWait = 60
  /// After the setup left the list, the agent must be there almost at once.
  private static let waitAfterSetup = 5

  init(connection: ServerConnection, outbox: ActionOutbox, draft: ChatDraft) {
    self.connection = connection
    self.outbox = outbox
    self.draft = draft
    connection.onAgentsChanged = { [weak self] in self?.review() }
  }

  // MARK: - The sheet

  var project: Project? {
    connection.projects.first { $0.project == chosenProject }
  }

  func chooseProject(_ project: ProjectID) {
    guard sending == nil else { return }
    chosenProject = project
  }

  func problem(for project: ProjectID) -> String? {
    problem?.project == project ? problem?.message : nil
  }

  var listProblem: StartProblem? {
    guard let problem else { return nil }
    return isSheetOpen && problem.project == chosenProject ? nil : problem
  }

  func kind(in project: Project) -> AgentKind {
    if let chosenKind { return chosenKind }
    return switch project.kind {
    case .claude, .agy: project.kind ?? .claude
    case .unknown, nil: .claude
    }
  }

  func place(in project: Project) -> AgentPlace {
    project.worktrees ? chosenPlace ?? .worktree : .main
  }

  func program(in project: Project) -> Program {
    Program(project: project.project, kind: kind(in: project))
  }

  func catalog(of program: Program) -> Catalog {
    catalogs[program] ?? Catalog()
  }

  func chosenModel(for program: Program) -> AgentModel? {
    modelChoice?.program == program ? modelChoice?.model : nil
  }

  func chosenEffort(for program: Program) -> String? {
    modelChoice?.program == program ? modelChoice?.effort : nil
  }

  /// The model that a start uses now. `nil` when the app does not know the default.
  func effectiveModel(for program: Program) -> AgentModel? {
    chosenModel(for: program) ?? catalog(of: program).models.first(where: \.isDefault)
  }

  /// With `nil`, the default counts again. An effort that the model does not have goes away.
  func choose(model: AgentModel?, for program: Program) {
    let effort = chosenEffort(for: program)
    modelChoice = ModelChoice(program: program, model: model)
    let efforts = effectiveModel(for: program)?.efforts ?? []
    if let effort, efforts.contains(effort) { modelChoice?.effort = effort }
  }

  func choose(effort: String?, for program: Program) {
    modelChoice = ModelChoice(
      program: program, model: chosenModel(for: program), effort: effort)
  }

  /// Loads the models of a program. A cancelled load changes nothing any more: the owner chose
  /// another program.
  func loadModels(of program: Program) async {
    // Without a connection, the sheet says so, and it loads again with a new one.
    catalogs[program] = Catalog(
      models: catalog(of: program).models, isLoading: connection.isReady)
    guard connection.isReady else { return }
    do {
      let models = try await connection.loadModels(of: program.project, kind: program.kind)
      guard !Task.isCancelled else { return }
      catalogs[program] = Catalog(models: models)
      dropGoneChoices(of: program)
    } catch {
      guard !Task.isCancelled else { return }
      catalogs[program]?.isLoading = false
      catalogs[program]?.problem = error.localizedDescription
    }
  }

  private func dropGoneChoices(of program: Program) {
    let models = catalog(of: program).models
    let effort = chosenEffort(for: program)
    let model = chosenModel(for: program).flatMap { chosen in
      models.first { $0.model == chosen.model }
    }
    guard model != nil || effort != nil else {
      if modelChoice?.program == program { modelChoice = nil }
      return
    }
    choose(model: model, for: program)
  }

  func sheetDidOpen() {
    isSheetOpen = true
  }

  func sheetDidClose() {
    isSheetOpen = false
    if problem?.project == chosenProject { problem = nil }
  }

  func dismissProblem() {
    problem = nil
  }

  /// Puts the prompt and the choices of a start that is late back into the sheet.
  @discardableResult
  func takeBack(_ start: Start) -> Bool {
    guard sending == nil,
      starts.contains(where: { $0.id == start.id }),
      connection.projects.contains(where: { $0.project == start.request.project })
    else { return false }
    forget(start.id)
    draft.restore(start.request.prompt)
    chosenProject = start.request.project
    chosenKind = start.request.kind
    chosenPlace = start.request.place
    modelChoice = ModelChoice(
      program: Program(project: start.request.project, kind: start.request.kind),
      model: start.request.model, effort: start.request.effort)
    return true
  }

  /// Forgets a start and its prompt.
  func forget(_ id: ActionID) {
    starts.removeAll { $0.id == id }
    secondsLeft[id] = nil
    lastSetupStates[id] = nil
  }

  // MARK: - Start

  var canStart: Bool {
    sending == nil && connection.isReady
      && (draft.hasText || !draft.images.isEmpty) && draft.readyImages != nil
  }

  /// Starts an agent with the draft as its first prompt. The draft stays until Chasm took it.
  func start(in project: Project) {
    guard canStart, let images = draft.readyImages else { return }
    let program = program(in: project)
    let request = NewAgentRequest(
      project: project.project, projectName: project.name, kind: program.kind,
      place: place(in: project), prompt: PromptContent(text: draft.trimmedText, images: images),
      model: chosenModel(for: program), effort: chosenEffort(for: program))
    problem = nil
    ownerWentOn()
    let delivery = outbox.send(.newAgent(request))
    sending = Start(id: delivery.id, request: request)
    Task {
      let worked = await delivery.task.value
      finish(delivery.id, worked: worked)
    }
  }

  /// The owner opened a chat or starts another agent, so no earlier start opens its chat.
  func ownerWentOn() {
    sending?.opensChat = false
    for index in starts.indices { starts[index].opensChat = false }
  }

  private func finish(_ id: ActionID, worked: Bool) {
    guard let start = sending, start.id == id else { return }
    sending = nil
    // `nil` when the app does not use this Mac any more.
    let failure = outbox.entries.first { $0.id == id }?.problem
    outbox.dismiss(id)
    // Only the answer can be lost. Then a second start would make a second agent.
    let isThere = connection.agent(startedBy: id) != nil || setup(of: id) != nil
    guard worked || isThere else {
      problem = failure.map { StartProblem(project: start.request.project, message: $0.message) }
      return
    }
    draft.clearText()
    draft.removeAllImages()
    chosenKind = nil
    chosenPlace = nil
    modelChoice = nil
    starts.append(start)
    secondsLeft[id] = Self.longestWait
    review()
    runClock()
  }

  // MARK: - After the start

  private func setup(of start: ActionID) -> Setup? {
    connection.setups.first { $0.setup.rawValue == start.rawValue }
  }

  private func review() {
    for start in starts {
      let setup = setup(of: start.id)
      // After a restart, the server does not know any more which action started an agent.
      if let agent = connection.agent(startedBy: start.id)
        ?? setup?.agent.flatMap(connection.agent(for:))
      {
        forget(start.id)
        if start.request.sendsPromptLater {
          for setting in start.request.settings { outbox.send(setting, to: agent.agent) }
          outbox.send(.prompt(start.request.prompt, mode: .steer), to: agent.agent)
        }
        if start.opensChat, !start.isLate { agentToOpen = agent.agent }
      } else if let setup {
        lastSetupStates[start.id] = setup.state
        secondsLeft[start.id] = Self.waitAfterSetup
      } else if hasOwnerEndedSetup(of: start.id) {
        forget(start.id)
      }
    }
  }

  /// `true` when the owner stopped or removed the setup, here or on the Mac. Else Chasm removed the
  /// worktree itself, and the owner must get the prompt back.
  private func hasOwnerEndedSetup(of start: ActionID) -> Bool {
    guard let state = lastSetupStates[start] else { return false }
    return state == .stopping || state == .stopped
      || outbox.hasEnded(SetupID(rawValue: start.rawValue))
  }

  private func runClock() {
    guard clock == nil else { return }
    clock = Task { [weak self] in
      while true {
        try? await Task.sleep(for: .seconds(1))
        guard let self else { return }
        guard tick() else {
          clock = nil
          return
        }
      }
    }
  }

  /// Returns `false` when no start can become late any more.
  private func tick() -> Bool {
    for index in starts.indices where !starts[index].isLate {
      let id = starts[index].id
      // A setup can take much longer than any wait here.
      guard setup(of: id) == nil, connection.isReady else { continue }
      secondsLeft[id, default: 0] -= 1
      if secondsLeft[id, default: 0] < 0 { starts[index].isLate = true }
    }
    return starts.contains { !$0.isLate }
  }
}
