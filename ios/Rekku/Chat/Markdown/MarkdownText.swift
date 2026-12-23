import SwiftUI

/// A Markdown text as blocks. It parses only when `text` changes, and a block that did not change
/// does not draw again, so the text can stream in.
struct MarkdownText: View {
  let text: String

  var body: some View {
    MarkdownBlocks(blocks: MarkdownParser.blocks(in: text))
      .frame(maxWidth: .infinity, alignment: .leading)
  }
}

struct MarkdownBlocks: View {
  let blocks: [MarkdownBlock]
  var spacing: CGFloat = 10

  var body: some View {
    VStack(alignment: .leading, spacing: spacing) {
      // New text only adds blocks at the end, so the place is the identity.
      ForEach(blocks.enumerated(), id: \.offset) { _, block in
        MarkdownBlockView(block: block)
          .equatable()
      }
    }
  }
}

struct MarkdownBlockView: View, Equatable {
  let block: MarkdownBlock

  nonisolated static func == (first: Self, second: Self) -> Bool {
    first.block == second.block
  }

  var body: some View {
    switch block {
    case .heading(let level, let text):
      Text(InlineMarkdown.attributed(text))
        .font(headingFont(level))
        .foregroundStyle(Theme.strong)
        .padding(.top, 4)
        .textSelection(.enabled)
        .accessibilityAddTraits(.isHeader)
    case .paragraph(let text):
      Text(InlineMarkdown.attributed(text))
        .textSelection(.enabled)
    case .code(let language, let text, _):
      CodeBlockView(language: language, code: text)
    case .quote(let blocks):
      MarkdownBlocks(blocks: blocks)
        .foregroundStyle(Theme.muted)
        .padding(.leading, 14)
        .overlay(alignment: .leading) {
          Capsule()
            .fill(Theme.border)
            .frame(width: 3)
        }
    case .list(let items):
      MarkdownListView(items: items)
    case .table(let table):
      MarkdownTableView(table: table)
    case .divider:
      Divider()
        .overlay(Theme.border)
        .padding(.vertical, 4)
    }
  }

  private func headingFont(_ level: Int) -> Font {
    switch level {
    case 1: .title2.bold()
    case 2: .title3.bold()
    case 3: .headline
    default: .subheadline.bold()
    }
  }
}

private struct MarkdownListView: View {
  let items: [MarkdownListItem]

  var body: some View {
    VStack(alignment: .leading, spacing: 6) {
      ForEach(items.enumerated(), id: \.offset) { _, item in
        HStack(alignment: .firstTextBaseline, spacing: 8) {
          MarkdownListMarker(marker: item.marker)
          if item.marker == .task(isDone: true) {
            MarkdownBlocks(blocks: item.blocks, spacing: 6)
              .foregroundStyle(Theme.muted)
          } else {
            MarkdownBlocks(blocks: item.blocks, spacing: 6)
          }
        }
      }
    }
  }
}

private struct MarkdownListMarker: View {
  let marker: MarkdownListItem.Marker

  @ScaledMetric(relativeTo: .body) private var width = 16.0

  var body: some View {
    Group {
      switch marker {
      case .bullet:
        Text(verbatim: "•")
          .accessibilityHidden(true)
      case .number(let number):
        Text(verbatim: "\(number).")
          .monospacedDigit()
      case .task(let isDone):
        Image(systemName: isDone ? "checkmark.circle.fill" : "circle")
          .foregroundStyle(isDone ? Theme.done : Theme.muted)
          .accessibilityLabel(isDone ? "Done" : "Not done")
          .accessibilityRemoveTraits(.isSelected)
      }
    }
    .foregroundStyle(Theme.muted)
    .frame(minWidth: width, alignment: .trailing)
  }
}

private struct MarkdownTableView: View {
  let table: MarkdownTable

  var body: some View {
    ScrollView(.horizontal) {
      Grid(alignment: .topLeading, horizontalSpacing: 16, verticalSpacing: 8) {
        MarkdownTableRow(cells: table.header, alignments: table.alignments)
          .fontWeight(.semibold)
          .foregroundStyle(Theme.strong)
        ForEach(table.rows.enumerated(), id: \.offset) { _, row in
          Divider()
            .overlay(Theme.border)
          MarkdownTableRow(cells: row, alignments: table.alignments)
        }
      }
      .font(.subheadline)
      .padding(12)
    }
    .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
    .background(Theme.panel, in: .rect(cornerRadius: 12))
  }
}

private struct MarkdownTableRow: View {
  let cells: [String]
  let alignments: [MarkdownTable.Alignment]

  var body: some View {
    GridRow {
      ForEach(cells.enumerated(), id: \.offset) { column, cell in
        CappedWidth(maxWidth: 240) {
          Text(InlineMarkdown.attributed(cell))
            .textSelection(.enabled)
        }
        .gridColumnAlignment(alignment(of: column))
      }
    }
  }

  private func alignment(of column: Int) -> HorizontalAlignment {
    switch alignments[column] {
    case .leading: .leading
    case .center: .center
    case .trailing: .trailing
    }
  }
}

/// Wraps a text that is wider than `maxWidth`. In a sideways scroll view a `frame` does not do
/// this, because the text gets no width to fit into.
private struct CappedWidth: Layout {
  let maxWidth: CGFloat

  func sizeThatFits(
    proposal: ProposedViewSize, subviews: Subviews, cache: inout ()
  ) -> CGSize {
    guard let subview = subviews.first else { return .zero }
    let ideal = subview.sizeThatFits(.unspecified)
    guard ideal.width > maxWidth else { return ideal }
    return subview.sizeThatFits(ProposedViewSize(width: maxWidth, height: nil))
  }

  func placeSubviews(
    in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()
  ) {
    subviews.first?.place(at: bounds.origin, proposal: ProposedViewSize(bounds.size))
  }
}

enum InlineMarkdown {
  /// Reads bold, italic, code, and links. Only web and mail links stay links: an agent's text can
  /// hold a path, or a `rekku:` link that would pair the app with another Mac.
  static func attributed(_ text: String) -> AttributedString {
    let options = AttributedString.MarkdownParsingOptions(
      interpretedSyntax: .inlineOnlyPreservingWhitespace)
    guard var result = try? AttributedString(markdown: text, options: options) else {
      return AttributedString(text)
    }
    for run in result.runs {
      let intent = run.inlinePresentationIntent ?? []
      if intent.contains(.code) {
        result[run.range].backgroundColor = Theme.well
      } else if intent.contains(.stronglyEmphasized), run.link == nil {
        result[run.range].foregroundColor = Theme.strong
      }
      if let link = run.link, !["https", "http", "mailto"].contains(link.scheme?.lowercased()) {
        result[run.range].link = nil
      }
    }
    return result
  }
}

#if DEBUG
  #Preview("Blocks") {
    ScrollView {
      MarkdownText(text: DemoMac.markdownSample)
        .padding()
    }
  }
#endif
