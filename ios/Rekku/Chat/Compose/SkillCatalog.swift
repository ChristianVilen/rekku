import Foundation
import Observation
import RekkuProtocol

/// The skills and commands that the owner used last. Both skill lists show them first.
@MainActor
@Observable
final class RecentSkillStore {
  static let shared = RecentSkillStore()

  private static let storageKey = "rekku.recentSkills"
  private static let maxStored = 20

  private(set) var recentNames: [String] {
    didSet {
      UserDefaults.standard.set(recentNames, forKey: Self.storageKey)
    }
  }

  private init() {
    recentNames = UserDefaults.standard.stringArray(forKey: Self.storageKey) ?? []
  }

  func record(_ name: String) {
    let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return }
    var next = recentNames
    next.removeAll { $0 == trimmed }
    next.insert(trimmed, at: 0)
    if next.count > Self.maxStored {
      next.removeLast(next.count - Self.maxStored)
    }
    if next != recentNames {
      recentNames = next
    }
  }
}

struct SlashQuery: Equatable {
  let tokenRange: Range<String.Index>
  let query: String

  /// Extracts a trailing `/token` when `/` starts the draft or follows whitespace, and has no
  /// whitespace after it. Returns `nil` once the user types a space (for example after choosing
  /// a skill).
  static func activeToken(in draft: String) -> SlashQuery? {
    guard !draft.isEmpty else { return nil }
    if let last = draft.last, last.isWhitespace || last.isNewline {
      return nil
    }
    let tokenStart: String.Index
    if let lastSpace = draft.lastIndex(where: { $0.isWhitespace || $0.isNewline }) {
      tokenStart = draft.index(after: lastSpace)
    } else {
      tokenStart = draft.startIndex
    }
    guard tokenStart < draft.endIndex, draft[tokenStart] == "/" else { return nil }
    let queryStart = draft.index(after: tokenStart)
    let query = String(draft[queryStart..<draft.endIndex])
    // Do not trigger on filesystem paths like `/Users/foo`.
    guard !query.contains("/") else { return nil }
    return SlashQuery(tokenRange: tokenStart..<draft.endIndex, query: query)
  }

  /// Replaces the active `/query` token with `/<skillName> `.
  func replacing(in draft: String, with skillName: String) -> String {
    var updated = draft
    updated.replaceSubrange(tokenRange, with: "/\(skillName) ")
    return updated
  }
}

struct SkillSection: Identifiable, Equatable {
  let id: String
  let title: String
  let skills: [Command]
}

enum SkillMatcher {
  /// Groups the skills into Recent and all others.
  static func sections(for skills: [Command], recentNames: [String]) -> [SkillSection] {
    let recentSkills = Array(
      recentNames.compactMap { name in skills.first { $0.name == name } }.prefix(5))
    let recentSet = Set(recentSkills.map(\.name))
    let others =
      skills
      .filter { !recentSet.contains($0.name) }
      .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }

    var result: [SkillSection] = []
    if !recentSkills.isEmpty {
      result.append(SkillSection(id: "recent", title: "Recent", skills: recentSkills))
    }
    if !others.isEmpty {
      result.append(SkillSection(id: "all", title: "Skills and commands", skills: others))
    }
    return result
  }

  /// Replaces a `/query` at the end of the draft with the skill. Else it adds the skill at the end
  /// when the draft ends with a space or a newline, and at the start when it does not.
  static func insert(_ skillName: String, into draft: String) -> String {
    if let active = SlashQuery.activeToken(in: draft) {
      return active.replacing(in: draft, with: skillName)
    }
    let trimmed = draft.trimmingCharacters(in: .whitespacesAndNewlines)
    if trimmed.isEmpty {
      return "/\(skillName) "
    }
    if draft.hasSuffix(" ") || draft.hasSuffix("\n") {
      return "\(draft)/\(skillName) "
    }
    return "/\(skillName) \(draft)"
  }

  static func filter(_ skills: [Command], query: String, recentNames: [String]) -> [Command] {
    let trimmed = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let recentRanks = Dictionary(
      recentNames.enumerated().map { ($1, $0) },
      uniquingKeysWith: { first, _ in first }
    )

    if trimmed.isEmpty {
      return skills.sorted { lhs, rhs in
        compareDefault(lhs, rhs, recentRanks: recentRanks)
      }
    }

    var scored: [(skill: Command, score: Int)] = []
    scored.reserveCapacity(skills.count)
    for skill in skills {
      if let score = matchScore(skill, query: trimmed) {
        scored.append((skill, score))
      }
    }
    scored.sort { lhs, rhs in
      if lhs.score != rhs.score { return lhs.score < rhs.score }
      return compareDefault(lhs.skill, rhs.skill, recentRanks: recentRanks)
    }
    return scored.map(\.skill)
  }

  private static func compareDefault(
    _ lhs: Command, _ rhs: Command, recentRanks: [String: Int]
  ) -> Bool {
    let leftRecent = recentRanks[lhs.name] ?? Int.max
    let rightRecent = recentRanks[rhs.name] ?? Int.max
    if leftRecent != rightRecent { return leftRecent < rightRecent }
    return lhs.name.localizedStandardCompare(rhs.name) == .orderedAscending
  }

  private static func matchScore(_ skill: Command, query: String) -> Int? {
    let name = skill.name.lowercased()
    if name == query { return 0 }
    if name.hasPrefix(query) { return 1 }
    if name.contains("-\(query)") || name.contains("_\(query)") { return 2 }
    if name.contains(query) { return 3 }
    if isSubsequence(query, of: name) { return 4 }
    if let desc = skill.description?.lowercased(), desc.contains(query) { return 5 }
    return nil
  }

  private static func isSubsequence(_ needle: String, of haystack: String) -> Bool {
    var needleIndex = needle.startIndex
    var hayIndex = haystack.startIndex
    while needleIndex < needle.endIndex, hayIndex < haystack.endIndex {
      if needle[needleIndex] == haystack[hayIndex] {
        needleIndex = needle.index(after: needleIndex)
      }
      hayIndex = haystack.index(after: hayIndex)
    }
    return needleIndex == needle.endIndex
  }
}
