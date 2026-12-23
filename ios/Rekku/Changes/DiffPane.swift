import RekkuProtocol
import SwiftUI

/// The diff of the open file, with the previous and the next file.
struct DiffPane: View {
  let model: ChangesModel

  var body: some View {
    ZStack {
      if let file = model.openFile, let diff = model.openDiff {
        let index = model.openIndex
        DiffScroll(
          file: file, diff: diff, isGone: index == nil && model.list != nil,
          onRetry: { model.reloadOpenDiff() }
        )
        // Another file starts at its top.
        .id(file.path)
        .safeAreaInset(edge: .bottom, spacing: 0) {
          VStack(spacing: 0) {
            if diff.content != nil, let problem = diff.problem {
              ReloadProblemCard(title: "This diff can be old", message: problem) {
                model.reloadOpenDiff()
              }
            }
            FileSteps(
              index: index, count: model.list?.files.count ?? 0, previous: model.previousFile,
              next: model.nextFile, onOpen: { model.open($0) })
          }
        }
      } else {
        ContentUnavailableView("Select a file", systemImage: "plus.forwardslash.minus")
      }
    }
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .background(Theme.background, ignoresSafeAreaEdges: .all)
  }
}

private struct DiffScroll: View {
  let file: ChangedFile
  let diff: DiffModel
  /// `true` when the list does not have the file any more.
  let isGone: Bool
  let onRetry: () -> Void

  var body: some View {
    ScrollView {
      LazyVStack(alignment: .leading, spacing: 0) {
        DiffHeader(file: file, isGone: isGone)
          .padding(.bottom, 12)
        if let content = diff.content {
          if content.pieces.isEmpty {
            NoDiffView(state: content.diff.state)
          } else {
            ForEach(content.pieces) { piece in
              DetailPieceView(piece: piece)
            }
            if content.diff.cut {
              CutNotice()
                .padding(.top, 12)
            }
          }
        } else if let problem = diff.problem {
          LoadProblemView(title: "Cannot load the diff", message: problem, onRetry: onRetry)
        } else {
          ProgressView("Loading the diff")
            .frame(maxWidth: .infinity, minHeight: 200)
        }
      }
      .padding(16)
    }
  }
}

/// The full path and what happened to the file.
private struct DiffHeader: View {
  let file: ChangedFile
  let isGone: Bool

  var body: some View {
    VStack(alignment: .leading, spacing: 4) {
      Text(verbatim: file.path.breakablePath)
        .fontWeight(.semibold)
        .foregroundStyle(Theme.strong)
        .accessibilityLabel(Text(verbatim: file.path))
        .accessibilityAddTraits(.isHeader)
      // One line when it fits, else two.
      ViewThatFits(in: .horizontal) {
        HStack(alignment: .firstTextBaseline, spacing: 10) { change }
        VStack(alignment: .leading, spacing: 4) { change }
      }
      if isGone {
        Label("This file is not in the list any more.", systemImage: "exclamationmark.triangle")
          .font(.subheadline)
          .foregroundStyle(Theme.waiting)
          .padding(.top, 4)
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  @ViewBuilder private var change: some View {
    Text(verbatim: file.changeText.breakablePath)
      .font(.footnote)
      .foregroundStyle(Theme.muted)
      .accessibilityLabel(Text(verbatim: file.changeText))
    FileSize(file: file, color: Theme.muted)
  }
}

/// Why there are no lines to show.
private struct NoDiffView: View {
  let state: DiffState

  var body: some View {
    switch state {
    case .binary:
      ContentUnavailableView(
        "Binary file", systemImage: "doc", description: Text("It has no lines to show."))
    case .tooLarge, .unknown:
      ContentUnavailableView(
        "Too large", systemImage: "doc.text",
        description: Text("Look at this diff on the Mac."))
    case .unchanged, .text:
      ContentUnavailableView(
        "No changed lines", systemImage: "equal",
        description: Text("The content is the same, or the file is empty."))
    }
  }
}

/// The place of the open file in the list, between the buttons for the files next to it.
private struct FileSteps: View {
  /// `nil` when the list does not have the file any more.
  let index: Int?
  let count: Int
  let previous: ChangedFile?
  let next: ChangedFile?
  let onOpen: (ChangedFile) -> Void

  var body: some View {
    HStack(spacing: 0) {
      StepButton(title: "Previous file", symbolName: "chevron.left", file: previous, onOpen: onOpen)
      Text(index.map { "\($0 + 1) of \(count)" } ?? "Not in the list")
        .font(.subheadline)
        .monospacedDigit()
        .foregroundStyle(Theme.muted)
        .frame(maxWidth: .infinity)
        .accessibilityLabel(index.map { "File \($0 + 1) of \(count)" } ?? "Not in the list")
      StepButton(title: "Next file", symbolName: "chevron.right", file: next, onOpen: onOpen)
    }
    .padding(.horizontal, 8)
    .background(alignment: .top) {
      Rectangle()
        .fill(Theme.border)
        .frame(height: 1)
    }
    .background(Theme.panel, ignoresSafeAreaEdges: .all)
  }
}

private struct StepButton: View {
  let title: LocalizedStringKey
  let symbolName: String
  let file: ChangedFile?
  let onOpen: (ChangedFile) -> Void

  var body: some View {
    Button {
      if let file { onOpen(file) }
    } label: {
      Label(title, systemImage: symbolName)
        .labelStyle(.iconOnly)
        .fontWeight(.semibold)
        .foregroundStyle(file == nil ? Theme.border : Theme.accent)
        .frame(width: 64, height: 48)
        .contentShape(.rect)
    }
    .buttonStyle(.plain)
    .disabled(file == nil)
    .accessibilityValue(Text(verbatim: file?.name ?? ""))
  }
}
