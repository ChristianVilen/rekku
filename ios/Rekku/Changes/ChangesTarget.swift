import Foundation
import RekkuProtocol

/// The agent whose changes the screen **Changes** shows.
struct ChangesTarget: Hashable, Identifiable {
  let agent: AgentID

  var id: Self { self }
}

/// What the owner compares.
enum ChangesChoice: Hashable {
  case branch
  case uncommitted
  case turn(ChangesTurnID)

  var scope: ChangesScope {
    switch self {
    case .branch: .branch
    case .uncommitted: .uncommitted
    case .turn: .turn
    }
  }

  var turn: ChangesTurnID? {
    if case .turn(let turn) = self { turn } else { nil }
  }
}

extension Agent {
  /// `true` when the worktree has something to show in **Changes**.
  var hasChanges: Bool {
    uncommitted || (added ?? 0) > 0 || (deleted ?? 0) > 0 || (commits ?? 0) > 0
  }
}

extension ChangedFile {
  /// The part of the path after the last folder.
  var name: String {
    path.split(separator: "/").last.map(String.init) ?? path
  }

  /// `nil` for a file at the top of the worktree.
  var folder: String? {
    let folders = path.split(separator: "/").dropLast()
    return folders.isEmpty ? nil : folders.joined(separator: "/")
  }

  /// For example "Renamed from docs/pick.md".
  var changeText: String {
    switch (change, oldPath) {
    case (.added, _): String(localized: "Added")
    case (.deleted, _): String(localized: "Deleted")
    case (.renamed, let oldPath?): String(localized: "Renamed from \(oldPath)")
    case (.renamed, nil): String(localized: "Renamed")
    case (.copied, let oldPath?): String(localized: "Copied from \(oldPath)")
    case (.copied, nil): String(localized: "Copied")
    case (.type, _): String(localized: "File type changed")
    case (.modified, _), (.unknown, _): String(localized: "Changed")
    }
  }

  /// `true` for the usual change, which the list shows only with its symbol.
  var isOnlyModified: Bool {
    switch change {
    case .modified, .unknown: true
    default: false
    }
  }

  var symbolName: String {
    switch change {
    case .added: "plus.square"
    case .deleted: "minus.square"
    case .renamed: "arrow.right.square"
    case .copied: "plus.square.on.square"
    case .type: "arrow.triangle.2.circlepath"
    case .modified, .unknown: "pencil"
    }
  }
}

extension String {
  /// A path that can break its line between its words. SwiftUI would add a hyphen to a long name,
  /// which then looks like a part of it. Not for VoiceOver.
  var breakablePath: String {
    var path = ""
    var previous: Character?
    for character in self {
      if let previous, "/._-".contains(previous) || (previous.isLowercase && character.isUppercase)
      {
        path.append("\u{200B}")
      }
      path.append(character)
      previous = character
    }
    return path
  }
}
