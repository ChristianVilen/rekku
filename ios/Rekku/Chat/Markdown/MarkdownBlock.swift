/// One block of a Markdown text. A block has no ID: text that streams in only adds blocks at the
/// end, so the place of a block is its identity.
enum MarkdownBlock: Equatable, Sendable {
  case heading(level: Int, text: String)
  case paragraph(String)
  /// `isOpen` is `true` while the closing fence is missing, for example in streamed text.
  case code(language: String?, text: String, isOpen: Bool)
  case quote([MarkdownBlock])
  case list([MarkdownListItem])
  case table(MarkdownTable)
  case divider
}

struct MarkdownListItem: Equatable, Sendable {
  enum Marker: Equatable, Sendable {
    case bullet
    case number(Int)
    case task(isDone: Bool)
  }

  var marker: Marker
  var blocks: [MarkdownBlock]
}

struct MarkdownTable: Equatable, Sendable {
  enum Alignment: Equatable, Sendable {
    case leading, center, trailing
  }

  /// One entry for each column.
  var alignments: [Alignment]
  var header: [String]
  /// Each row has as many cells as the header.
  var rows: [[String]]
}
