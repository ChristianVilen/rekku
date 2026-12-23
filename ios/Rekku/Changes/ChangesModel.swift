import Foundation
import Observation
import RekkuProtocol
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "changes")

/// The screen **Changes** of one agent: the list of files, the open file, and the diffs that the
/// owner opened.
@MainActor
@Observable
final class ChangesModel {
  struct FileList: Equatable {
    let files: [ChangedFile]
    /// The number of changed files that are not in `files`.
    let more: Int
    /// Why there is nothing to compare.
    let message: String?
    let added: Int
    let deleted: Int

    init(_ changes: Changes) {
      files = changes.files
      more = changes.more ?? 0
      message = changes.message
      added = changes.files.reduce(0) { $0 + ($1.added ?? 0) }
      deleted = changes.files.reduce(0) { $0 + ($1.deleted ?? 0) }
    }
  }

  /// A change of one of these means that the list can be old.
  struct Circumstances: Equatable {
    var welcomeCount: Int
    var isReady: Bool
    var added: Int?
    var deleted: Int?
    var commits: Int?
    var uncommitted: Bool
  }

  /// The only place that the narrow layout pushes on the list.
  enum Place: Hashable {
    case diff
  }

  let agent: AgentID
  private(set) var choice = ChangesChoice.branch
  /// The turn of `choice`. The server can leave it out of a later list.
  private(set) var chosenTurn: ChangesTurn?
  private(set) var turns: [ChangesTurn] = []
  /// `nil` until the first answer for `choice`.
  private(set) var list: FileList?
  /// Why the last load of the list failed. The list before it stays.
  private(set) var problem: String?
  /// The file of the diff. It stays when a new list does not have it any more.
  private(set) var openFile: ChangedFile?
  private(set) var openDiff: DiffModel?
  /// `true` while the list and the diff are side by side.
  var isWide = false {
    didSet { loadOpenDiff() }
  }

  /// `true` when the narrow layout shows the diff and not the list.
  private var showsDiff = false

  @ObservationIgnored private let connection: ServerConnection
  /// The diffs that the owner opened for `choice`, the latest last.
  @ObservationIgnored private var diffs: [DiffModel] = []
  /// Counts the loads of the list, so that a late answer to an older one does nothing.
  @ObservationIgnored private var loadCount = 0
  @ObservationIgnored private var loadTask: Task<Void, Never>?
  @ObservationIgnored private var laterLoad: Task<Void, Never>?
  /// The file that was open before the owner chose something else to compare.
  @ObservationIgnored private var pathToReopen: String?

  /// An agent that works changes its files again and again.
  private static let reloadPause: Duration = .seconds(3)
  /// One diff can have 256 KiB.
  private static let mostDiffs = 20

  init(agent: AgentID, connection: ServerConnection) {
    self.agent = agent
    self.connection = connection
  }

  // MARK: - The list

  var circumstances: Circumstances {
    let agent = connection.agent(for: agent)
    return Circumstances(
      welcomeCount: connection.welcomeCount, isReady: connection.isReady, added: agent?.added,
      deleted: agent?.deleted, commits: agent?.commits, uncommitted: agent?.uncommitted ?? false)
  }

  func circumstancesDidChange(from old: Circumstances, to new: Circumstances) {
    if old == new || old.welcomeCount != new.welcomeCount || (!old.isReady && new.isReady) {
      load()
    } else if new.isReady {
      loadLater()
    }
  }

  func choose(_ choice: ChangesChoice) {
    guard choice != self.choice else { return }
    self.choice = choice
    chosenTurn = turns.first { $0.turn == choice.turn }
    pathToReopen = openFile?.path ?? pathToReopen
    list = nil
    diffs.removeAll()
    openFile = nil
    openDiff = nil
    load()
  }

  /// Loads the list again, and returns when that is done.
  func reload() async {
    await load().value
  }

  func close() {
    laterLoad?.cancel()
    loadCount += 1
  }

  /// Waits a moment and for the load that runs. Changes in that time do not start another load.
  ///
  /// Not after a failure: in a very large repository each load can fail after 10 seconds, and an
  /// agent that works would make the app try again without end.
  private func loadLater() {
    guard laterLoad == nil, problem == nil else { return }
    laterLoad = Task { [weak self] in
      try? await Task.sleep(for: Self.reloadPause)
      await self?.loadTask?.value
      guard let self, !Task.isCancelled else { return }
      laterLoad = nil
      if problem == nil { load(retriesDiff: false) }
    }
  }

  /// - Parameter retriesDiff: `true` to load the open diff again also when its last load failed.
  @discardableResult
  private func load(retriesDiff: Bool = true) -> Task<Void, Never> {
    laterLoad?.cancel()
    laterLoad = nil
    problem = nil
    if retriesDiff { openDiff?.forgetProblem() }
    loadCount += 1
    let count = loadCount
    let task = Task { [connection, agent, choice] in
      do {
        let changes = try await connection.loadChanges(of: agent, choice)
        guard loadCount == count else { return }
        show(changes)
      } catch {
        guard loadCount == count else { return }
        logger.error("loadChanges failed: \(error.localizedDescription, privacy: .public)")
        problem = error.localizedDescription
        loadOpenDiff()
      }
    }
    loadTask = task
    return task
  }

  private func show(_ changes: Changes) {
    turns = changes.turns ?? []
    list = FileList(changes)
    // The counts of a file can be the same after a change, so each diff can be old.
    for diff in diffs { diff.isOld = true }
    let path = openFile?.path ?? pathToReopen
    pathToReopen = nil
    if let file = changes.files.first(where: { $0.path == path }) {
      if openFile == nil { show(file) } else { openFile = file }
    }
    loadOpenDiff()
  }

  // MARK: - The open file

  /// The navigation path of the narrow layout.
  var places: [Place] {
    get { showsDiff && !isWide ? [.diff] : [] }
    set {
      // The wide layout has no path, and SwiftUI can write that here.
      if !isWide { showsDiff = !newValue.isEmpty }
    }
  }

  /// The place of the open file in the list. `nil` when the list does not have it any more.
  var openIndex: Int? {
    guard let openFile else { return nil }
    return list?.files.firstIndex { $0.path == openFile.path }
  }

  var previousFile: ChangedFile? {
    guard let list, let index = openIndex ?? indexAfterOpenFile, index > 0 else { return nil }
    return list.files[index - 1]
  }

  var nextFile: ChangedFile? {
    guard let list, let index = openIndex.map({ $0 + 1 }) ?? indexAfterOpenFile,
      index < list.files.count
    else { return nil }
    return list.files[index]
  }

  func open(_ file: ChangedFile) {
    showsDiff = true
    show(file)
    openDiff?.forgetProblem()
    loadOpenDiff()
  }

  /// **Try again** after a diff did not load. It loads the list too, because the file or the turn
  /// can be gone.
  func reloadOpenDiff() {
    load()
  }

  /// Where the open file would be in a list that does not have it. The server sorts by the bytes of
  /// the path.
  private var indexAfterOpenFile: Int? {
    guard let list, let openFile else { return nil }
    return list.files.firstIndex {
      openFile.path.utf8.lexicographicallyPrecedes($0.path.utf8)
    } ?? list.files.count
  }

  private func show(_ file: ChangedFile) {
    openFile = file
    let diff = diffs.first { $0.path == file.path } ?? DiffModel(path: file.path)
    diffs.removeAll { $0 === diff }
    diffs.append(diff)
    if diffs.count > Self.mostDiffs { diffs.removeFirst() }
    openDiff = diff
  }

  /// Loads the diff of the open file when it is on the screen and missing or old. After a failure,
  /// only the owner or a new connection starts another try.
  private func loadOpenDiff() {
    guard let openFile, let openDiff, showsDiff || isWide, openDiff.isOld, !openDiff.isLoading,
      openDiff.problem == nil
    else { return }
    // The last diff of a file that is gone is better than none.
    if openIndex == nil, openDiff.content != nil { return }
    Task { [connection, agent, choice] in
      await openDiff.load {
        try await connection.loadDiff(of: agent, choice, file: openFile)
      }
      // A new list can have come in the meantime.
      loadOpenDiff()
    }
  }
}

/// The diff of one file.
@MainActor
@Observable
final class DiffModel {
  struct Content: Equatable, Sendable {
    let diff: FileDiff
    let pieces: [DetailPiece]
  }

  let path: String
  private(set) var content: Content?
  /// Why the last load failed. The content before it stays.
  private(set) var problem: String?
  /// `true` when the file can have another diff now.
  @ObservationIgnored fileprivate var isOld = true
  @ObservationIgnored fileprivate private(set) var isLoading = false

  init(path: String) {
    self.path = path
  }

  fileprivate func forgetProblem() {
    problem = nil
  }

  fileprivate func load(_ request: () async throws -> FileDiff) async {
    guard !isLoading else { return }
    isLoading = true
    defer { isLoading = false }
    isOld = false
    do {
      var diff = try await request()
      // The number of the request would make each answer different.
      diff.re = 0
      if diff != content?.diff { content = await Self.makeContent(of: diff) }
    } catch {
      logger.error("loadDiff failed: \(error.localizedDescription, privacy: .public)")
      isOld = true
      problem = error.localizedDescription
    }
  }

  @concurrent
  private nonisolated static func makeContent(of diff: FileDiff) async -> Content {
    let text = diff.state == .text ? diff.text ?? "" : ""
    return Content(
      diff: diff,
      pieces: text.isEmpty ? [] : DetailPiece.pieces(of: [DetailSection(format: .diff, text: text)])
    )
  }
}
