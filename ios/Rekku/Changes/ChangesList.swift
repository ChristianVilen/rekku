import RekkuProtocol
import SwiftUI

/// What the owner compares, the totals, and the changed files.
struct ChangesList: View {
  let model: ChangesModel

  var body: some View {
    let selectedPath = model.isWide ? model.openFile?.path : nil
    List {
      ChangesChoiceMenu(model: model)
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .modifier(PlainListRow())
      if let list = model.list {
        if list.files.isEmpty {
          NoChangesView(message: list.message)
            .modifier(PlainListRow())
        } else {
          ChangesSummary(
            fileCount: list.files.count, more: list.more, added: list.added, deleted: list.deleted
          )
          .padding(.horizontal, 16)
          .padding(.bottom, 8)
          .modifier(PlainListRow())
          ForEach(list.files) { file in
            ChangedFileRow(file: file, isSelected: file.path == selectedPath) { model.open(file) }
              .modifier(PlainListRow())
          }
        }
      } else if let problem = model.problem {
        LoadProblemView(title: "Cannot load the changes", message: problem) {
          Task { await model.reload() }
        }
        .modifier(PlainListRow())
      } else {
        ProgressView("Loading the changes")
          .frame(maxWidth: .infinity, minHeight: 200)
          .modifier(PlainListRow())
      }
    }
    .listStyle(.plain)
    .environment(\.defaultMinListRowHeight, 0)
    .scrollContentBackground(.hidden)
    .refreshable { await model.reload() }
    .safeAreaInset(edge: .bottom, spacing: 0) {
      if model.list != nil, let problem = model.problem {
        ReloadProblemCard(title: "This list can be old", message: problem) {
          Task { await model.reload() }
        }
      }
    }
  }
}

private struct ChangesChoiceMenu: View {
  let model: ChangesModel

  var body: some View {
    Menu {
      ChoiceToggle(title: Text("All changes of the branch"), choice: .branch, model: model)
      ChoiceToggle(title: Text("Uncommitted changes"), choice: .uncommitted, model: model)
      if !model.turns.isEmpty {
        Section("Changes of one turn") {
          ForEach(model.turns) { turn in
            ChoiceToggle(
              title: Text(verbatim: turn.shortTitle), detail: turn.timeText,
              choice: .turn(turn.turn), model: model)
          }
        }
      }
    } label: {
      HStack(spacing: 9) {
        VStack(alignment: .leading, spacing: 1) {
          title
            .fontWeight(.semibold)
            .foregroundStyle(Theme.strong)
            .lineLimit(3)
          if let turn = model.chosenTurn {
            Text(verbatim: turn.timeText)
              .font(.footnote)
              .foregroundStyle(Theme.muted)
          }
        }
        .multilineTextAlignment(.leading)
        .frame(maxWidth: .infinity, alignment: .leading)
        Image(systemName: "chevron.up.chevron.down")
          .font(.footnote.weight(.semibold))
          .foregroundStyle(Theme.muted)
      }
      .padding(.horizontal, 12)
      .padding(.vertical, 10)
      .frame(minHeight: 50)
      .background(Theme.background, in: .rect(cornerRadius: 12))
      .overlay {
        RoundedRectangle(cornerRadius: 12)
          .strokeBorder(Theme.border, lineWidth: 1)
      }
      .contentShape(.rect(cornerRadius: 12))
    }
    .menuOrder(.fixed)
    .accessibilityLabel("Compare")
    .accessibilityValue(title)
  }

  private var title: Text {
    switch model.choice {
    case .branch: Text("All changes of the branch")
    case .uncommitted: Text("Uncommitted changes")
    case .turn: Text(verbatim: model.chosenTurn?.title ?? "")
    }
  }
}

private struct ChoiceToggle: View {
  let title: Text
  var detail: String? = nil
  let choice: ChangesChoice
  let model: ChangesModel

  var body: some View {
    Toggle(isOn: Binding(get: { model.choice == choice }, set: { _ in model.choose(choice) })) {
      title
      if let detail { Text(verbatim: detail) }
    }
  }
}

extension ChangesTurn {
  /// Short enough for a menu, on one line.
  fileprivate var shortTitle: String {
    let line = title.split(whereSeparator: \.isWhitespace).joined(separator: " ")
    return line.count > 60 ? "\(line.prefix(60))…" : line
  }

  /// The time, with the date when it is not today.
  fileprivate var timeText: String {
    date.formatted(
      date: Calendar.current.isDateInToday(date) ? .omitted : .abbreviated, time: .shortened)
  }
}

private struct ChangesSummary: View {
  let fileCount: Int
  let more: Int
  let added: Int
  let deleted: Int

  var body: some View {
    let count = fileCount + more
    VStack(alignment: .leading, spacing: 4) {
      HStack(spacing: 10) {
        Text(count == 1 ? "1 file" : "\(count) files")
          .fontWeight(.semibold)
          .foregroundStyle(Theme.text)
        LineCounts(added: added, deleted: deleted)
      }
      .font(.subheadline)
      if more > 0 {
        Text(
          more == 1
            ? "1 more file is not in this list and not in the line counts."
            : "\(more) more files are not in this list and not in the line counts."
        )
        .font(.footnote)
        .foregroundStyle(Theme.muted)
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .accessibilityElement(children: .combine)
  }
}

struct LineCounts: View {
  let added: Int
  let deleted: Int

  var body: some View {
    HStack(spacing: 6) {
      if added > 0 {
        Text(verbatim: "+\(added)")
          .foregroundStyle(Theme.added)
          .accessibilityLabel(added == 1 ? "1 line added" : "\(added) lines added")
      }
      if deleted > 0 {
        Text(verbatim: "−\(deleted)")
          .foregroundStyle(Theme.removed)
          .accessibilityLabel(deleted == 1 ? "1 line deleted" : "\(deleted) lines deleted")
      }
    }
    .font(.footnote.monospaced())
    .fixedSize()
  }
}

private struct ChangedFileRow: View {
  let file: ChangedFile
  let isSelected: Bool
  let onOpen: () -> Void

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    // At accessibility text sizes the counts go under the path, so that it keeps its width.
    let layout =
      dynamicTypeSize.isAccessibilitySize
      ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4))
      : AnyLayout(HStackLayout(alignment: .firstTextBaseline, spacing: 9))
    Button(action: onOpen) {
      layout {
        ChangeSymbol(
          name: file.symbolName, color: symbolColor,
          label: file.isOnlyModified ? file.changeText : nil)
        VStack(alignment: .leading, spacing: 2) {
          Text(verbatim: file.name.breakablePath)
            .foregroundStyle(Theme.strong)
            .accessibilityLabel(Text(verbatim: file.name))
          if let folder = file.folder {
            Text(verbatim: folder.breakablePath)
              .font(.footnote)
              .foregroundStyle(detailColor)
              .accessibilityLabel(Text(verbatim: folder))
          }
          if !file.isOnlyModified {
            Text(verbatim: file.changeText.breakablePath)
              .font(.footnote)
              .foregroundStyle(detailColor)
              .accessibilityLabel(Text(verbatim: file.changeText))
          }
        }
        .multilineTextAlignment(.leading)
        .frame(maxWidth: .infinity, alignment: .leading)
        FileSize(file: file, color: detailColor)
      }
      .padding(.horizontal, 10)
      .padding(.vertical, 8)
      .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
      .background(isSelected ? Theme.raised : .clear, in: .rect(cornerRadius: 9))
      .padding(.horizontal, 6)
      .contentShape(.rect)
      .accessibilityElement(children: .combine)
    }
    .buttonStyle(.plain)
    .accessibilityAddTraits(isSelected ? .isSelected : [])
  }

  private var detailColor: Color { isSelected ? Theme.soft : Theme.muted }

  private var symbolColor: Color {
    switch file.change {
    case .added: Theme.added
    case .deleted: Theme.removed
    case .renamed, .copied, .type: Theme.accent
    case .modified, .unknown: detailColor
    }
  }
}

private struct ChangeSymbol: View {
  let name: String
  let color: Color
  /// `nil` when a text of the row says the same.
  let label: String?

  @ScaledMetric(relativeTo: .body) private var width = 22.0

  var body: some View {
    // The symbols have different widths, and the names must be in one line.
    Image(systemName: name)
      .foregroundStyle(color)
      .frame(width: width)
      .accessibilityLabel(Text(verbatim: label ?? ""))
      .accessibilityHidden(label == nil)
  }
}

/// The line counts, or that the file is binary.
struct FileSize: View {
  let file: ChangedFile
  let color: Color

  var body: some View {
    if file.binary {
      Text("Binary")
        .font(.footnote)
        .foregroundStyle(color)
        .fixedSize()
    } else {
      LineCounts(added: file.added ?? 0, deleted: file.deleted ?? 0)
    }
  }
}

private struct NoChangesView: View {
  let message: String?

  var body: some View {
    ContentUnavailableView {
      Label(
        message == nil ? "No changes" : "Nothing to compare", systemImage: "plus.forwardslash.minus"
      )
    } description: {
      if let message { Text(verbatim: message) }
    }
  }
}

/// A load failed, and there is no content.
struct LoadProblemView: View {
  let title: LocalizedStringKey
  let message: String
  let onRetry: () -> Void

  var body: some View {
    ContentUnavailableView {
      Label(title, systemImage: "exclamationmark.triangle")
    } description: {
      Text(verbatim: message)
    } actions: {
      Button("Try again", action: onRetry)
        .buttonStyle(CardButtonStyle(look: .prominent))
    }
  }
}
