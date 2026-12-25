/// Splits a Markdown text into blocks. The text inside a block keeps its inline Markdown.
///
/// It reads what agents write and not all of CommonMark. It differs on purpose in two points: a
/// line break in a paragraph stays a line break, and a list can start directly after a paragraph
/// line at any indentation.
enum MarkdownParser {
  /// Deeper quotes and lists are plain text, so that a strange text cannot fill the stack.
  private static let maxDepth = 8

  private static let maxTableColumns = 50
  /// A view draws all cells of a table at once.
  private static let maxTableCells = 2_000

  /// `maxCells` is for a caller that draws only a part of a table at a time. It does not count for a
  /// table in a quote or a list. A larger table becomes code.
  static func blocks(in text: String, maxCells: Int = maxTableCells) -> [MarkdownBlock] {
    let lines = text.utf8.split(separator: UInt8(ascii: "\n"), omittingEmptySubsequences: false)
      .map { line in
        Line(Substring(line.last == UInt8(ascii: "\r") ? line.dropLast() : line))
      }
    return blocks(in: lines[...], depth: 0, maxCells: maxCells)
  }

  private static func blocks(
    in lines: ArraySlice<Line>, depth: Int, maxCells: Int = maxTableCells
  ) -> [MarkdownBlock] {
    var blocks: [MarkdownBlock] = []
    var paragraph: [Substring] = []
    var index = lines.startIndex

    func endParagraph() {
      guard !paragraph.isEmpty else { return }
      blocks.append(.paragraph(paragraph.joined(separator: "\n")))
      paragraph.removeAll()
    }

    while index < lines.endIndex {
      let line = lines[index]
      if line.isBlank {
        endParagraph()
        index += 1
      } else if let fence = Fence(line) {
        endParagraph()
        blocks.append(codeBlock(fence, in: lines, from: &index))
      } else if let heading = heading(line) {
        endParagraph()
        blocks.append(heading)
        index += 1
      } else if !paragraph.isEmpty, let level = underlineLevel(line) {
        let text = paragraph.joined(separator: "\n")
        paragraph.removeAll()
        blocks.append(.heading(level: level, text: text))
        index += 1
      } else if isDivider(line) {
        endParagraph()
        blocks.append(.divider)
        index += 1
      } else if depth < maxDepth, line.text.first == ">" {
        endParagraph()
        blocks.append(quote(in: lines, from: &index, depth: depth))
      } else if depth < maxDepth, ListMarker(line) != nil {
        endParagraph()
        blocks.append(list(in: lines, from: &index, depth: depth))
      } else if let table = table(in: lines, from: &index, maxCells: maxCells) {
        endParagraph()
        blocks.append(table)
      } else if paragraph.isEmpty, line.indent >= 4 {
        blocks.append(indentedCode(in: lines, from: &index))
      } else {
        paragraph.append(line.text)
        index += 1
      }
    }
    endParagraph()
    return blocks
  }

  // MARK: - Code

  private struct Fence {
    let mark: Character
    let count: Int
    let indent: Int
    let language: String?

    init?(_ line: Line) {
      guard let mark = line.text.first, mark == "`" || mark == "~" else { return nil }
      let count = line.text.prefix { $0 == mark }.count
      guard count >= 3 else { return nil }
      let info = line.text.dropFirst(count)
      // This is code inside a line, for example ```a``` in a sentence.
      guard mark == "~" || !info.contains("`") else { return nil }
      self.mark = mark
      self.count = count
      indent = line.indent
      language = info.split(separator: " ").first.map(String.init)
    }

    func isClosed(by line: Line) -> Bool {
      guard line.text.first == mark else { return false }
      let count = line.text.prefix { $0 == mark }.count
      return count >= self.count && line.text.dropFirst(count).allSatisfy(\.isWhitespace)
    }
  }

  private static func codeBlock(
    _ fence: Fence, in lines: ArraySlice<Line>, from index: inout Int
  ) -> MarkdownBlock {
    index += 1
    var code: [Substring] = []
    var isOpen = true
    while index < lines.endIndex, isOpen {
      let line = lines[index]
      if fence.isClosed(by: line) {
        isOpen = false
      } else {
        code.append(line.dropping(columns: fence.indent).whole)
      }
      index += 1
    }
    return .code(language: fence.language, text: code.joined(separator: "\n"), isOpen: isOpen)
  }

  private static func indentedCode(
    in lines: ArraySlice<Line>, from index: inout Int
  ) -> MarkdownBlock {
    var code: [Substring] = []
    while index < lines.endIndex, lines[index].isBlank || lines[index].indent >= 4 {
      code.append(lines[index].dropping(columns: 4).whole)
      index += 1
    }
    while let last = code.last, last.allSatisfy(\.isWhitespace) { code.removeLast() }
    return .code(language: nil, text: code.joined(separator: "\n"), isOpen: false)
  }

  // MARK: - Headings and dividers

  private static func heading(_ line: Line) -> MarkdownBlock? {
    guard line.indent < 4, line.text.first == "#" else { return nil }
    let level = line.text.prefix { $0 == "#" }.count
    let rest = line.text.dropFirst(level)
    guard level <= 6, rest.isEmpty || rest.first == " " else { return nil }
    var text = rest.trimmingSpaces()
    // A heading can end with marks too: "## Title ##".
    let withoutMarks = text.trimmingSuffix { $0 == "#" }
    if withoutMarks.isEmpty || withoutMarks.last == " " { text = withoutMarks.trimmingSpaces() }
    return .heading(level: level, text: String(text))
  }

  /// The level that a line of `===` or `---` gives to the paragraph above it.
  private static func underlineLevel(_ line: Line) -> Int? {
    let text = line.text.trimmingSpaces()
    guard line.indent < 4, text.count >= 2 else { return nil }
    if text.allSatisfy({ $0 == "=" }) { return 1 }
    if text.allSatisfy({ $0 == "-" }) { return 2 }
    return nil
  }

  private static func isDivider(_ line: Line) -> Bool {
    guard line.indent < 4, let mark = line.text.first, "-*_".contains(mark) else { return false }
    var count = 0
    for character in line.text {
      if character == mark {
        count += 1
      } else if character != " " {
        return false
      }
    }
    return count >= 3
  }

  // MARK: - Quotes and lists

  private static func quote(
    in lines: ArraySlice<Line>, from index: inout Int, depth: Int
  ) -> MarkdownBlock {
    var content: [Line] = []
    while index < lines.endIndex, lines[index].text.first == ">" {
      let rest = lines[index].text.dropFirst()
      content.append(Line(rest.first == " " ? rest.dropFirst() : rest))
      index += 1
    }
    return .quote(blocks(in: content[...], depth: depth + 1))
  }

  private struct ListMarker {
    let marker: MarkdownListItem.Marker
    /// The column where the content of the item starts.
    let contentColumn: Int
    let content: Substring

    init?(_ line: Line) {
      let text = line.text
      var width = 1
      var marker = MarkdownListItem.Marker.bullet
      if let first = text.first, "-*+".contains(first) {
      } else {
        let digits = text.prefix { $0.isASCII && $0.isNumber }
        guard (1...9).contains(digits.count), let number = Int(digits),
          let end = text.dropFirst(digits.count).first, end == "." || end == ")"
        else { return nil }
        marker = .number(number)
        width = digits.count + 1
      }
      let rest = text.dropFirst(width)
      guard rest.isEmpty || rest.first == " " || rest.first == "\t" else { return nil }
      let spaces = rest.prefix { $0 == " " || $0 == "\t" }.count
      // With five or more spaces, the item starts with indented code.
      let gap = (1...4).contains(spaces) ? spaces : 1
      contentColumn = line.indent + width + gap
      var content = rest.dropFirst(gap)
      for (mark, isDone) in [("[ ]", false), ("[x]", true), ("[X]", true)]
      where content.hasPrefix(mark) {
        let text = content.dropFirst(mark.count)
        guard text.isEmpty || text.first == " " else { continue }
        marker = .task(isDone: isDone)
        content = text.dropFirst()
      }
      self.marker = marker
      self.content = content
    }

    var isNumber: Bool {
      if case .number = marker { return true }
      return false
    }
  }

  private static func list(
    in lines: ArraySlice<Line>, from index: inout Int, depth: Int
  ) -> MarkdownBlock {
    let listIndent = lines[index].indent
    let first = ListMarker(lines[index])
    let isNumbered = first?.isNumber
    var items: [MarkdownListItem] = []

    while index < lines.endIndex {
      // Blank lines between items belong to the list only when another item comes.
      var next = index
      while next < lines.endIndex, lines[next].isBlank { next += 1 }
      guard next < lines.endIndex, lines[next].indent < listIndent + 4 || items.isEmpty,
        !isDivider(lines[next]), let marker = ListMarker(lines[next]),
        marker.isNumber == isNumbered
      else { break }

      var content = [Line(marker.content)]
      index = next + 1
      while index < lines.endIndex {
        let line = lines[index]
        if line.isBlank {
          content.append(line)
        } else if line.indent >= marker.contentColumn {
          content.append(line.dropping(columns: marker.contentColumn))
        } else if line.indent > lines[next].indent, ListMarker(line) != nil {
          // A nested item with less indentation than the text of its parent.
          content.append(line.dropping(columns: line.indent))
        } else if content.last?.isBlank != true, ListMarker(line) == nil, !startsBlock(line) {
          // The next line of the same paragraph can have no indentation.
          content.append(Line(line.text))
        } else {
          break
        }
        index += 1
      }
      // The blank lines at the end are outside the item.
      while content.count > 1, content.last?.isBlank == true {
        content.removeLast()
        index -= 1
      }
      // As in CommonMark, only the number of the first item counts.
      var itemMarker = marker.marker
      if case .number = itemMarker, case .number(let start)? = first?.marker {
        itemMarker = .number(start + items.count)
      }
      items.append(
        MarkdownListItem(marker: itemMarker, blocks: blocks(in: content[...], depth: depth + 1)))
    }
    return .list(items)
  }

  private static func startsBlock(_ line: Line) -> Bool {
    Fence(line) != nil || heading(line) != nil || isDivider(line) || line.text.first == ">"
  }

  // MARK: - Tables

  private static func table(
    in lines: ArraySlice<Line>, from index: inout Int, maxCells: Int
  ) -> MarkdownBlock? {
    guard lines[index].text.contains("|"), index + 1 < lines.endIndex,
      let alignments = alignments(lines[index + 1])
    else { return nil }
    let header = cells(lines[index])
    guard header.count == alignments.count else { return nil }
    let rowLines = lines[(index + 2)...].prefix { !$0.isBlank && $0.text.contains("|") }
    let source = lines[index..<rowLines.endIndex]
    index = rowLines.endIndex
    guard header.count <= maxTableColumns, header.count * (rowLines.count + 1) <= maxCells else {
      let text = source.map(\.whole).joined(separator: "\n")
      return .code(language: nil, text: text, isOpen: false)
    }
    let rows = rowLines.map { line in
      let row = Array(cells(line).prefix(header.count))
      return row + Array(repeating: "", count: header.count - row.count)
    }
    return .table(MarkdownTable(alignments: alignments, header: header, rows: rows))
  }

  /// Reads the line under the header, for example `|:---|---:|`.
  private static func alignments(_ line: Line) -> [MarkdownTable.Alignment]? {
    guard line.text.contains("-"), line.text.allSatisfy({ "|:- \t".contains($0) }) else {
      return nil
    }
    var alignments: [MarkdownTable.Alignment] = []
    for cell in cells(line) {
      guard cell.contains("-") else { return nil }
      alignments.append(
        cell.last == ":" ? (cell.first == ":" ? .center : .trailing) : .leading)
    }
    return alignments
  }

  private static func cells(_ line: Line) -> [String] {
    var cells: [String] = []
    var cell = ""
    var isEscaped = false
    var isCode = false
    var text = line.text.trimmingSpaces()
    if text.first == "|" { text = text.dropFirst() }
    for character in text {
      if isEscaped {
        cell += character == "|" ? "|" : "\\\(character)"
        isEscaped = false
      } else if character == "\\" {
        isEscaped = true
      } else if character == "|", !isCode {
        cells.append(String(cell[...].trimmingSpaces()))
        cell = ""
      } else {
        if character == "`" { isCode.toggle() }
        cell.append(character)
      }
    }
    if isEscaped { cell.append("\\") }
    let last = cell[...].trimmingSpaces()
    if !last.isEmpty || text.last != "|" { cells.append(String(last)) }
    return cells
  }
}

/// One line with its indentation, in columns. A tab counts as 4 columns.
private struct Line {
  let whole: Substring
  let indent: Int
  /// The line without its indentation.
  let text: Substring

  init(_ whole: Substring) {
    self.whole = whole
    var indent = 0
    var end = whole.startIndex
    loop: while end < whole.endIndex {
      switch whole[end] {
      case " ": indent += 1
      case "\t": indent += 4
      default: break loop
      }
      end = whole.index(after: end)
    }
    self.indent = indent
    text = whole[end...]
  }

  var isBlank: Bool { text.isEmpty }

  func dropping(columns: Int) -> Line {
    var left = columns
    var start = whole.startIndex
    while left > 0, start < text.startIndex {
      left -= whole[start] == "\t" ? 4 : 1
      start = whole.index(after: start)
    }
    return Line(whole[start...])
  }
}

extension Substring {
  fileprivate func trimmingSpaces() -> Substring {
    drop { $0 == " " || $0 == "\t" }.trimmingSuffix { $0 == " " || $0 == "\t" }
  }

  fileprivate func trimmingSuffix(while predicate: (Character) -> Bool) -> Substring {
    var end = endIndex
    while end > startIndex {
      let previous = index(before: end)
      guard predicate(self[previous]) else { break }
      end = previous
    }
    return self[..<end]
  }
}
