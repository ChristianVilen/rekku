#if DEBUG
  import Foundation
  import RekkuProtocol

  // The invented changes of the demo:
  //
  // - `approvalAgent` has files of all kinds, a diff that is cut, and turns. One turn needs 3
  //   seconds, and one is gone. The diff of `Sources/Login/Gone.swift` is gone too.
  // - `workingAgent` edits a file about every 20 seconds. Each second time, a file appears or goes.
  // - `laterWaitingAgent` has more files than the server sends.
  // - `onlyAgent` has no git repository. The agents without line counts have no changes.
  extension DemoMac {
    struct DemoFile {
      var file: ChangedFile
      var isUncommitted = false
      var turn: ChangesTurnID?
      /// `nil` when the diff is gone.
      var diff: DiffState? = .text
    }

    private static let slowTurn = ChangesTurnID(rawValue: "turn-slow")
    private static let goneTurn = ChangesTurnID(rawValue: "turn-gone")
    private static let lastTurn = ChangesTurnID(rawValue: "turn-last")
    private static let mostFiles = 1_000
    private static let mostBytes = 256 * 1_024
    private static let notes = DemoFile(
      file: ChangedFile(path: "Docs/ForecastNotes.md", change: .added, added: 9),
      isUncommitted: true)

    /// Agents in one worktree have the same changes.
    private func worktree(of agent: AgentID) -> String? {
      agents.first { $0.agent == agent }.map { "\($0.project)/\($0.worktree)" }
    }

    // MARK: - Requests

    static func time(for request: LoadChanges) -> Duration {
      request.turn == slowTurn ? .seconds(3) : .milliseconds(500)
    }

    func loadChanges(_ request: LoadChanges) throws(Refusal) -> Changes {
      guard let worktree = worktree(of: request.agent) else {
        throw Refusal(code: .unknownAgent, message: "This agent does not exist any more.")
      }
      if options.failsChanges {
        changesTries += 1
        if changesTries % 2 == 1 {
          throw Refusal(code: .chasmUnavailable, message: "Chasm did not answer in time.")
        }
      }
      if request.agent == Self.onlyAgent {
        return Changes(
          re: request.id, files: [], message: "This agent does not work in a git repository.")
      }
      let turns = request.agent == Self.approvalAgent ? Self.makeChangesTurns() : nil
      if request.turn == Self.goneTurn {
        return Changes(
          re: request.id, files: [], message: "Chasm does not have the changes of this turn.",
          turns: turns)
      }
      let files = (changedFiles[worktree] ?? [])
        .filter { file in
          switch request.scope {
          case .uncommitted: file.isUncommitted
          case .turn: file.turn == request.turn
          case .branch, .unknown: true
          }
        }
        .map(\.file)
      return Changes(
        re: request.id, files: Array(files.prefix(Self.mostFiles)),
        more: files.count > Self.mostFiles ? files.count - Self.mostFiles : nil, turns: turns)
    }

    func loadDiff(_ request: LoadDiff) throws(Refusal) -> FileDiff {
      if options.failsChanges {
        diffTries += 1
        if diffTries % 2 == 1 {
          throw Refusal(code: .chasmUnavailable, message: "Chasm did not answer in time.")
        }
      }
      let files = worktree(of: request.agent).flatMap { changedFiles[$0] } ?? []
      guard let file = files.first(where: { $0.file.path == request.path }), let state = file.diff
      else {
        throw Refusal(code: .serverError, message: "This file has no changes any more.")
      }
      guard state == .text else { return FileDiff(re: request.id, state: state) }
      let text = Self.makeDiff(of: file.file)
      let isCut = text.utf8.count > Self.mostBytes
      return FileDiff(
        re: request.id, state: .text,
        text: isCut ? String(decoding: text.utf8.prefix(Self.mostBytes), as: UTF8.self) : text,
        cut: isCut)
    }

    // MARK: - Files

    /// `agent` edits its files, and all agents of the worktree get the new line counts.
    func editFiles(of agent: AgentID) {
      guard let worktree = worktree(of: agent), var files = changedFiles[worktree],
        let index = files.firstIndex(where: { $0.file.path.hasSuffix("ForecastChart.swift") })
      else { return }
      let added = (files[index].file.added ?? 0) + 3
      files[index].file.added = added
      if added % 2 == 0 {
        if files.contains(where: { $0.file.path == Self.notes.file.path }) {
          files.removeAll { $0.file.path == Self.notes.file.path }
        } else {
          files.append(Self.notes)
        }
      }
      changedFiles[worktree] = files.sorted { $0.file.path < $1.file.path }
      countLines()
      sendAgents()
    }

    /// Gives the agents the line counts of their files.
    func countLines() {
      for index in agents.indices {
        guard let files = changedFiles["\(agents[index].project)/\(agents[index].worktree)"]
        else { continue }
        let added = files.reduce(0) { $0 + ($1.file.added ?? 0) }
        let deleted = files.reduce(0) { $0 + ($1.file.deleted ?? 0) }
        agents[index].added = added > 0 ? added : nil
        agents[index].deleted = deleted > 0 ? deleted : nil
      }
    }

    static func makeChangedFiles() -> [String: [DemoFile]] {
      let files = [
        "weather-app/main": [
          DemoFile(
            file: ChangedFile(
              path: "Sources/Forecast/ForecastChart.swift", change: .modified, added: 84,
              deleted: 27), isUncommitted: true),
          DemoFile(
            file: ChangedFile(
              path: "Sources/Forecast/ForecastScreen.swift", change: .modified, added: 21,
              deleted: 4), isUncommitted: true),
          notes,
        ],
        "weather-app/new-icons": [
          DemoFile(file: ChangedFile(path: "Icons.json", change: .modified, added: 12)),
          DemoFile(
            file: ChangedFile(path: "Images/rain.png", change: .modified, binary: true),
            diff: .binary),
        ],
        "weather-app/fix-login": makeFilesOfAllKinds(),
        "notes-server/search-index-with-a-long-branch-name": (1...1_012).map { number in
          let part = String(format: "%04d", number)
          return DemoFile(
            file: ChangedFile(
              path: "index/shard-\(part)/words-\(part).json", change: .modified, added: 2,
              deleted: number % 3 == 0 ? 1 : nil), isUncommitted: number % 2 == 0)
        },
      ]
      return files.mapValues { $0.sorted { $0.file.path < $1.file.path } }
    }

    private static func makeFilesOfAllKinds() -> [DemoFile] {
      [
        DemoFile(
          file: ChangedFile(
            path: "Sources/Login/SessionStore.swift", change: .modified, added: 34, deleted: 8),
          isUncommitted: true, turn: lastTurn),
        DemoFile(
          file: ChangedFile(path: "Sources/Login/RestoreSession.swift", change: .added, added: 41),
          turn: lastTurn),
        DemoFile(
          file: ChangedFile(path: "Sources/Login/OldSession.swift", change: .deleted, deleted: 26),
          turn: slowTurn),
        DemoFile(
          file: ChangedFile(
            path: "Sources/Login/LoginScreen.swift", oldPath: "Sources/Start/StartScreen.swift",
            change: .renamed, added: 3, deleted: 2)),
        DemoFile(
          file: ChangedFile(
            path: "Docs/login.md", oldPath: "Docs/start.md", change: .renamed), diff: .unchanged),
        DemoFile(
          file: ChangedFile(
            path: "Tests/LoginAfterUpdateTests.swift", oldPath: "Tests/LoginTests.swift",
            change: .copied, added: 5, deleted: 1), isUncommitted: true),
        DemoFile(
          file: ChangedFile(path: "Config/shared.json", change: .type, added: 1, deleted: 14)),
        DemoFile(
          file: ChangedFile(path: "Images/login-background.png", change: .added, binary: true),
          diff: .binary),
        DemoFile(
          file: ChangedFile(path: "Data/cities.json", change: .modified, added: 9_000),
          diff: .tooLarge),
        DemoFile(
          file: ChangedFile(path: "Data/stations.txt", change: .added, added: 8_500)),
        DemoFile(
          file: ChangedFile(path: "Sources/Login/Empty.swift", change: .added), diff: .text),
        DemoFile(
          file: ChangedFile(path: "Sources/Login/Gone.swift", change: .modified, added: 1),
          diff: nil),
        DemoFile(
          file: ChangedFile(
            path: "Sources/Login/Platform/Phone/Restart/Recovery/Internal/Compatibility/"
              + "SessionRecoveryAfterAnUpdateOfTheAppCoordinatorConfiguration.swift",
            change: .modified, added: 12, deleted: 5), isUncommitted: true),
        DemoFile(
          file: ChangedFile(path: "Sources/Login/Token.swift", change: .unknown("newChange"))),
      ]
    }

    private static func makeChangesTurns() -> [ChangesTurn] {
      let now = Int(Date.now.timeIntervalSince1970)
      return [
        ChangesTurn(
          turn: lastTurn, title: "The login fails after I restart the app. Please fix it.",
          at: now - 240),
        ChangesTurn(
          turn: slowTurn,
          title:
            "Remove the old session.\nKeep the tests, and tell me which files used it, because I "
            + "want to look at each one of them before the release",
          at: now - 7_200),
        ChangesTurn(turn: goneTurn, title: "Read the login code first", at: now - 3 * 86_400),
      ]
    }

    // MARK: - Diffs

    private static func makeDiff(of file: ChangedFile) -> String {
      let added = file.added ?? 0
      let deleted = file.deleted ?? 0
      switch file.change {
      case .added where added > 0:
        return "@@ -0,0 +1,\(added) @@\n" + (1...added).map { "+\(line($0))\n" }.joined()
      case .deleted where deleted > 0:
        return "@@ -1,\(deleted) +0,0 @@\n" + (1...deleted).map { "-\(line($0))\n" }.joined()
      default:
        break
      }
      var text = ""
      var addedLeft = added
      var deletedLeft = deleted
      var start = 10
      while addedLeft + deletedLeft > 0 {
        let removes = min(deletedLeft, 6)
        let adds = deletedLeft > 6 ? min(addedLeft, 9) : addedLeft
        text += "@@ -\(start),\(removes + 4) +\(start),\(adds + 4) @@\n"
        text += " \(line(start))\n \(line(start + 1))\n"
        text += (0..<removes).map { "-\(line(start + 2 + $0))\n" }.joined()
        text += (0..<adds).map { "+\(line(start + 40 + $0))\n" }.joined()
        text += " \(line(start + 20))\n \n"
        addedLeft -= adds
        deletedLeft -= removes
        start += 60
      }
      return text
    }

    private static func line(_ number: Int) -> String {
      switch number % 7 {
      case 0: ""
      case 1: "func step\(number)(at hour: Int) -> Double {"
      case 2: "  // Station \(number) reports every ten minutes."
      case 3:
        "  let value = stations[\(number)].measurements.filter { $0.isValid }.map(\\.value).max()"
      case 4: "  guard hour < \(number) else { return 0 }"
      case 5: "  return Double(hour) * \(number).5"
      default: "}"
      }
    }
  }
#endif
