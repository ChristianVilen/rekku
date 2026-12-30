import RekkuProtocol
import Testing

@Suite struct MatchedTextTests {
  /// The text with its matches in brackets.
  private func marked(_ text: String, _ matches: [TextMatch]?) -> String {
    MatchedText.parts(of: text, matches: matches)
      .map { $0.isMatch ? "[\($0.text)]" : $0.text }
      .joined()
  }

  private func match(_ start: Int, _ end: Int) -> TextMatch { TextMatch(start: start, end: end) }

  @Test func `The offsets count UTF-8 bytes`() {
    #expect(
      marked("Sort the päron by harvest week", [match(19, 26)])
        == "Sort the päron by [harvest] week")
  }

  @Test func `Several matches can come in any order and overlap`() {
    #expect(
      marked("one two three", [match(8, 13), match(0, 3), match(1, 5)]) == "[one t]wo [three]")
  }

  @Test func `Without matches, the text is one part`() {
    #expect(marked("one", nil) == "one")
    #expect(marked("one", []) == "one")
    #expect(MatchedText.parts(of: "", matches: [match(0, 1)]).isEmpty)
  }

  @Test(arguments: [
    (-1, 2), (0, 100), (3, 3), (3, 1), (Int.min, Int.max), (100, 200), (Int.max, Int.min),
  ])
  func `A bad range marks nothing`(start: Int, end: Int) {
    #expect(marked("päron", [match(start, end)]) == "päron")
  }

  /// "ä" is the bytes 1 and 2, and the family is one character of 18 bytes.
  @Test func `A range that starts or ends inside a character marks the whole character`() {
    #expect(marked("päron", [match(2, 4)]) == "p[är]on")
    #expect(marked("a👨‍👩‍👧b", [match(5, 6)]) == "a[👨‍👩‍👧]b")
  }

  // MARK: - Words

  @Test func `A chat matches when each word is in one of its texts`() {
    let words = SearchWords("  Harvest   päron ")
    #expect(words.areAll(in: ["Sort the PARON", "harvesting"]))
    #expect(!words.areAll(in: ["Sort the päron"]))
    #expect(SearchWords(" \n").isEmpty)
    #expect(SearchWords("").areAll(in: []))
  }

  @Test func `A query ends before the character that does not fit in 1 KiB`() {
    let full = String(repeating: "a", count: 1024)
    #expect(SearchWords.limitedQuery(full) == full)
    #expect(SearchWords.limitedQuery(full + "b") == full)
    #expect(SearchWords.limitedQuery(full.dropLast() + "äb") == full.dropLast())
    #expect(SearchWords.limitedQuery("") == "")
  }

  @Test func `The matches of the words have UTF-8 offsets`() {
    let text = "Päron and paron"
    let matches = SearchWords("paron and").matches(in: text)
    #expect(marked(text, matches) == "[Päron] [and] [paron]")
  }
}
