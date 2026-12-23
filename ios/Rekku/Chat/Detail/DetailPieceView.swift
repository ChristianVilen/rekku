import RekkuProtocol
import SwiftUI

/// All pieces of the sections, one under the other. Only for a short content.
struct DetailSectionsView: View {
  let sections: [DetailSection]

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      ForEach(DetailPiece.pieces(of: sections)) { piece in
        DetailPieceView(piece: piece)
      }
    }
  }
}

struct DetailPieceView: View {
  let piece: DetailPiece

  var body: some View {
    content
      .padding(.top, piece.needsGap ? 10 : 0)
  }

  @ViewBuilder private var content: some View {
    switch piece.content {
    case .title(let title):
      Text(title)
        .font(.caption.weight(.semibold))
        .foregroundStyle(Theme.muted)
        .padding(.top, piece.id == 0 ? 0 : 12)
        .padding(.bottom, 4)
        .accessibilityAddTraits(.isHeader)
    case .markdown(let block):
      MarkdownBlockView(block: block)
        .equatable()
        .frame(maxWidth: .infinity, alignment: .leading)
    case .code(let code):
      Text(verbatim: code)
        .font(.footnote.monospaced())
        .textSelection(.enabled)
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(CodePieceBackground(isFirst: piece.isFirst, isLast: piece.isLast))
    case .diff(let line):
      DiffLineView(line: line)
        .modifier(CodePieceBackground(isFirst: piece.isFirst, isLast: piece.isLast))
    }
  }
}

/// A line of a diff. The sign at its start says the same as the colour.
private struct DiffLineView: View {
  let line: DiffLine

  var body: some View {
    Text(verbatim: line.text.isEmpty ? " " : line.text)
      .font(.footnote.monospaced().weight(isChange ? .medium : .regular))
      .foregroundStyle(isChange ? Theme.text : Theme.muted)
      .textSelection(.enabled)
      .frame(maxWidth: .infinity, alignment: .leading)
      .padding(.vertical, 1)
      .background(color.opacity(0.2).padding(.horizontal, -CodePieceBackground.padding))
      .accessibilityLabel(label)
  }

  private var isChange: Bool {
    line.kind == .added || line.kind == .removed
  }

  private var color: Color {
    switch line.kind {
    case .added: Theme.added
    case .removed: Theme.removed
    case .context, .place: .clear
    }
  }

  private var label: Text {
    switch line.kind {
    case .added: Text("Added: \(String(line.text.dropFirst()))")
    case .removed: Text("Removed: \(String(line.text.dropFirst()))")
    case .context, .place: Text(verbatim: line.text)
    }
  }
}

/// Puts the pieces of one block of code on what looks like one background.
private struct CodePieceBackground: ViewModifier {
  let isFirst: Bool
  let isLast: Bool

  static let padding: CGFloat = 12

  func body(content: Content) -> some View {
    let top: CGFloat = isFirst ? 12 : 0
    let bottom: CGFloat = isLast ? 12 : 0
    let shape = UnevenRoundedRectangle(
      topLeadingRadius: top, bottomLeadingRadius: bottom, bottomTrailingRadius: bottom,
      topTrailingRadius: top)
    content
      .padding(.horizontal, Self.padding)
      .padding(.top, isFirst ? 10 : 0)
      .padding(.bottom, isLast ? 10 : 0)
      .background(Theme.well)
      .clipShape(shape)
  }
}
