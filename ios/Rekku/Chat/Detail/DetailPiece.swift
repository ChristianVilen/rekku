import RekkuProtocol

/// A small part of the content of an opened item or of an approval. A section can have 256 KiB,
/// and one `Text` with all of it stops the app for seconds. So a section becomes many pieces, and a
/// lazy stack draws only the ones on the screen.
struct DetailPiece: Identifiable, Equatable, Sendable {
  enum Content: Equatable, Sendable {
    case title(String)
    case markdown(MarkdownBlock)
    case code(String)
    case diff(DiffLine)
  }

  /// The place of the piece. The pieces of one text never change their order.
  let id: Int
  let content: Content
  /// For the rounded corners and the padding of a code background.
  var isFirst = false
  var isLast = false
  /// `true` when the piece has a space above it.
  var needsGap = false

  private static let linesPerPiece = 40
  private static let charactersPerPiece = 2_000
  /// The most list items, table rows, or blocks of a quote in one piece.
  private static let blocksPerPiece = 20
  /// More than in the chat, because a long table becomes many pieces.
  private static let maxTableCells = 100_000

  static func pieces(of sections: [DetailSection]) -> [DetailPiece] {
    var pieces: [DetailPiece] = []
    for section in sections {
      if let title = section.title {
        pieces.append(DetailPiece(id: pieces.count, content: .title(title)))
      }
      var isSectionStart = true
      for block in blocks(of: section) {
        for (index, content) in block.enumerated() {
          // The pieces of one block of code touch, so that they look like one background.
          let isNextPiece = if case .markdown = content { true } else { index == 0 }
          pieces.append(
            DetailPiece(
              id: pieces.count, content: content, isFirst: index == 0,
              isLast: index == block.count - 1,
              needsGap: isSectionStart ? section.title == nil && !pieces.isEmpty : isNextPiece))
          isSectionStart = false
        }
      }
    }
    return pieces
  }

  /// The pieces of each block. Code and diffs are one block.
  private static func blocks(of section: DetailSection) -> [[Content]] {
    switch section.format {
    case .markdown:
      MarkdownParser.blocks(in: section.text, maxCells: maxTableCells).map(contents(of:))
    case .diff:
      [lines(of: section.text).map { .diff(DiffLine($0)) }]
    case .code, .unknown:
      [codePieces(section.text)]
    }
  }

  private static func contents(of block: MarkdownBlock) -> [Content] {
    switch block {
    case .code(_, let text, _) where text.utf8.count > 4 * charactersPerPiece:
      codePieces(text)
    case .paragraph(let text) where text.utf8.count > 4 * charactersPerPiece:
      split(text[...]).map { .markdown(.paragraph(String($0))) }
    case .list(let items):
      chunks(of: items).map { .markdown(.list($0)) }
    case .quote(let blocks):
      chunks(of: blocks).map { .markdown(.quote($0)) }
    case .table(let table) where table.rows.count > blocksPerPiece:
      chunks(of: table.rows).map { rows in
        var part = table
        part.rows = rows
        return .markdown(.table(part))
      }
    default:
      [.markdown(block)]
    }
  }

  private static func chunks<Element>(of elements: [Element]) -> [[Element]] {
    stride(from: 0, to: elements.count, by: blocksPerPiece).map { start in
      Array(elements[start..<min(start + blocksPerPiece, elements.count)])
    }
  }

  private static func codePieces(_ text: String) -> [Content] {
    var pieces: [Content] = []
    var piece: [Substring] = []
    var size = 0
    func endPiece() {
      guard !piece.isEmpty else { return }
      pieces.append(.code(piece.joined(separator: "\n")))
      piece.removeAll()
      size = 0
    }
    for line in lines(of: text) {
      if piece.count == linesPerPiece || size + line.utf8.count > charactersPerPiece { endPiece() }
      piece.append(line)
      size += line.utf8.count
    }
    endPiece()
    return pieces
  }

  /// The lines of a text. A very long line becomes more than one.
  private static func lines(of text: String) -> [Substring] {
    // "\r\n" is one `Character` in Swift, so a split on "\n" does not find it.
    var lines = text.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline)
    if lines.last?.isEmpty == true { lines.removeLast() }
    return lines.flatMap(split)
  }

  private static func split(_ text: Substring) -> [Substring] {
    guard text.utf8.count > charactersPerPiece else { return [text] }
    var parts: [Substring] = []
    var rest = text
    while !rest.isEmpty {
      let part = rest.prefix(charactersPerPiece)
      parts.append(part)
      rest = rest[part.endIndex...]
    }
    return parts
  }
}

struct DiffLine: Equatable, Sendable {
  enum Kind: Equatable, Sendable {
    case added, removed, context
    /// The place of a change, for example `@@ -1,2 +1,2 @@`.
    case place
  }

  let kind: Kind
  let text: String

  init(_ line: Substring) {
    text = String(line)
    kind =
      switch line.first {
      case "+": .added
      case "-": .removed
      case "@": .place
      default: .context
      }
  }
}

extension [DetailSection] {
  /// The start of the content, short enough to stay in the chat. `isShort` is `true` when this is
  /// not everything.
  func preview(maxLines: Int = 16, maxCharacters: Int = 1_200) -> (
    sections: [DetailSection], isShort: Bool
  ) {
    var linesLeft = maxLines
    var charactersLeft = maxCharacters
    var preview: [DetailSection] = []
    for section in self {
      guard linesLeft > 0, charactersLeft > 0 else { return (preview, true) }
      var end = section.text.startIndex
      while end < section.text.endIndex, linesLeft > 0, charactersLeft > 0 {
        if section.text[end].isNewline { linesLeft -= 1 }
        charactersLeft -= 1
        end = section.text.index(after: end)
      }
      linesLeft -= 1
      var part = section
      part.text = String(section.text[..<end])
      preview.append(part)
      if section.text[end...].contains(where: { !$0.isWhitespace }) { return (preview, true) }
    }
    return (preview, false)
  }
}
