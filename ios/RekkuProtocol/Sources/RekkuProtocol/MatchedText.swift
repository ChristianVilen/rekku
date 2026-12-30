import Foundation

/// A text of the server with the places where it has the words of a search.
public enum MatchedText {
  public struct Part: Equatable, Sendable {
    public let text: String
    public let isMatch: Bool
  }

  /// Splits the text at its matches. A range that is not inside the text marks nothing. A range that
  /// starts or ends inside a character marks the whole character.
  public static func parts(of text: String, matches: [TextMatch]?) -> [Part] {
    let length = text.utf8.count
    var matches = (matches ?? [])
      .filter { $0.start >= 0 && $0.start < $0.end && $0.end <= length }
      .sorted { $0.start < $1.start }[...]
    var parts: [Part] = []
    var current = ""
    var isMatch = false
    var offset = 0
    for character in text {
      let end = offset + character.utf8.count
      while let match = matches.first, match.end <= offset { matches.removeFirst() }
      let isInMatch = matches.contains { $0.start < end && $0.end > offset }
      if isInMatch != isMatch, !current.isEmpty {
        parts.append(Part(text: current, isMatch: isMatch))
        current = ""
      }
      isMatch = isInMatch
      current.append(character)
      offset = end
    }
    if !current.isEmpty { parts.append(Part(text: current, isMatch: isMatch)) }
    return parts
  }
}

/// The words of a search, for the chats that the app already has.
public struct SearchWords: Equatable, Sendable {
  private let words: [String]

  public init(_ query: String) {
    words = query.split(whereSeparator: \.isWhitespace).map(String.init)
  }

  public var isEmpty: Bool { words.isEmpty }

  /// The start of a query that the server takes: at most 1 KiB of UTF-8.
  public static func limitedQuery(_ query: some StringProtocol) -> String {
    var limited = ""
    var length = 0
    for character in query {
      length += character.utf8.count
      guard length <= 1024 else { break }
      limited.append(character)
    }
    return limited
  }

  /// `true` when each word is in one of the texts. Upper case and accents do not count.
  public func areAll(in texts: [String]) -> Bool {
    words.allSatisfy { word in
      texts.contains { $0.range(of: word, options: Self.options) != nil }
    }
  }

  public func matches(in text: String) -> [TextMatch] {
    words.flatMap { word in
      var matches: [TextMatch] = []
      var rest = text.startIndex..<text.endIndex
      while let found = text.range(of: word, options: Self.options, range: rest),
        !found.isEmpty
      {
        matches.append(
          TextMatch(
            start: text.utf8.distance(from: text.startIndex, to: found.lowerBound),
            end: text.utf8.distance(from: text.startIndex, to: found.upperBound)))
        rest = found.upperBound..<text.endIndex
      }
      return matches
    }
  }

  private static let options: String.CompareOptions = [.caseInsensitive, .diacriticInsensitive]
}
