import RekkuProtocol
import SwiftUI

/// What the agent wants to do, and the buttons to allow or deny it.
struct ApprovalContent: View {
  let title: String
  let sections: [DetailSection]
  /// What **Always allow** allows from now on.
  let always: String?
  let isEnabled: Bool
  let maxHeight: CGFloat
  /// The value is `true` for **Always allow**.
  let onAllow: (Bool) -> Void
  let onDeny: () -> Void

  var body: some View {
    let title = title.showingHiddenCharacters
    Text(title)
      .font(.headline)
      .foregroundStyle(Theme.strong)
      .accessibilityAddTraits(.isHeader)
    if !sections.isEmpty {
      let isCut = sections.contains(where: \.cut)
      // The buttons and the notice need the rest of the card.
      ApprovalSections(
        title: title, sections: sections.map(\.showingHiddenCharacters), isCut: isCut,
        maxHeight: maxHeight - (isCut ? 390 : 340))
      if isCut {
        Label {
          Text("The text is cut. Read the rest on the Mac before you allow it.")
        } icon: {
          Image(systemName: "exclamationmark.triangle.fill")
            .foregroundStyle(Theme.waiting)
        }
        .font(.footnote.weight(.semibold))
        .foregroundStyle(Theme.text)
      }
    }
    VStack(spacing: 10) {
      Button("Allow") { onAllow(false) }
        .buttonStyle(CardButtonStyle(look: .prominent))
      if let always {
        Button {
          onAllow(true)
        } label: {
          let rule = Text(verbatim: always.showingHiddenCharacters)
            .font(.callout.monospaced()).fontWeight(.regular)
          Text("Always allow \(rule)")
        }
        .buttonStyle(CardButtonStyle())
      }
      Button("Deny", role: .destructive, action: onDeny)
        .buttonStyle(CardButtonStyle(look: .destructive))
    }
    .disabled(!isEnabled)
  }
}

extension DetailSection {
  fileprivate var showingHiddenCharacters: DetailSection {
    var section = self
    section.title = title?.showingHiddenCharacters
    section.text = text.showingHiddenCharacters
    return section
  }
}

/// The exact command or change. A long one scrolls, and opens on its own screen.
private struct ApprovalSections: View {
  let title: String
  let sections: [DetailSection]
  /// `true` when the server did not send all of the text.
  let isCut: Bool
  let maxHeight: CGFloat

  @State private var showsAll = false

  var body: some View {
    let extra = extraSection
    let extraHeight = extra == nil ? 0 : min(max(maxHeight * 0.4, 64), 110)
    let isLong = [mainSections, [extra].compactMap(\.self)].contains {
      $0.preview(maxLines: 6, maxCharacters: 240).isShort
    }
    VStack(alignment: .leading, spacing: 4) {
      sectionsView(
        mainSections,
        maxHeight: min(max(maxHeight - extraHeight, extra == nil ? 90 : 64), 220))
      // It scrolls by itself, so that a long command cannot hide it.
      if let extra {
        sectionsView([extra], maxHeight: extraHeight)
          .padding(.top, 4)
      }
      if isLong {
        ShowAllButton(title: buttonTitle) { showsAll = true }
      }
    }
    .sheet(isPresented: $showsAll) {
      DetailScreen(title: title, detail: .loaded(sections: sections, isCut: isCut))
    }
  }

  private func sectionsView(_ sections: [DetailSection], maxHeight: CGFloat) -> some View {
    // The card shows only a part of a very long text, because it has no lazy stack.
    let shown = sections.preview(maxLines: 80, maxCharacters: 6_000)
    return FittingScrollView(maxHeight: maxHeight) {
      VStack(alignment: .leading, spacing: 8) {
        DetailSectionsView(sections: shown.sections)
        if shown.isShort {
          Label(
            isCut ? "There is more. Tap “Show more”." : "This is not all. Tap “Show all”.",
            systemImage: "ellipsis"
          )
          .font(.footnote.weight(.semibold))
        }
      }
    }
  }

  private var buttonTitle: LocalizedStringKey {
    if isCut { return "Show more" }
    return lineCount == 1 ? "Show all" : "Show all \(lineCount) lines"
  }

  /// What the tool call sets besides the command or the change. The server gives it this title, see
  /// `approval` in `protocol/PROTOCOL.md`.
  private var extraSection: DetailSection? {
    guard sections.count > 1, let last = sections.last, last.title == "Also set" else { return nil }
    return last
  }

  private var mainSections: [DetailSection] {
    let sections = extraSection == nil ? sections : sections.dropLast()
    // The title of the card already says that one section is a command.
    guard sections.count == 1, sections[0].title == "Command" else { return sections }
    var section = sections[0]
    section.title = nil
    return [section]
  }

  private var lineCount: Int {
    sections.reduce(0) { count, section in
      // "\r\n" is one `Character` in Swift, so a split on "\n" does not find it.
      count
        + section.text.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline).count
    }
  }
}
