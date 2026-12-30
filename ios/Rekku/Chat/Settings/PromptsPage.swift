import RekkuProtocol
import SwiftUI

/// **Your prompts**: what the owner wrote in a chat, the newest first, with a filter.
struct PromptsPage: View {
  let onOpen: (SentPrompt) -> Void

  @State private var list: PromptListModel
  @State private var filter = ""

  init(load: @escaping PromptListModel.Load, onOpen: @escaping (SentPrompt) -> Void) {
    self.onOpen = onOpen
    _list = State(initialValue: PromptListModel(load: load))
  }

  var body: some View {
    let words = SearchWords(filter)
    let shown = list.prompts.filter { words.areAll(in: [$0.text]) }
    List {
      if !shown.isEmpty {
        Section {
          ForEach(shown) { prompt in
            Button {
              onOpen(prompt)
            } label: {
              PromptRow(prompt: prompt)
            }
            .buttonStyle(.plain)
          }
        }
        .listRowBackground(Theme.background)
        .listRowSeparatorTint(Theme.border)
      }
      if list.hasLoaded, list.hasOlder {
        OlderPromptsSection(
          isLoading: list.isLoading, problem: list.problem, isFiltered: !words.isEmpty
        ) {
          Task { await list.loadMore() }
        }
      }
    }
    .listStyle(.insetGrouped)
    .scrollDismissesKeyboard(.immediately)
    .themedForm()
    .overlay {
      if !list.hasLoaded {
        if let problem = list.problem, !list.isLoading {
          LoadProblemView(title: "Cannot show your prompts", message: problem) {
            Task { await list.loadMore() }
          }
        } else {
          ProgressView("Loading your prompts")
        }
      } else if shown.isEmpty, !list.hasOlder {
        ContentUnavailableView(
          words.isEmpty ? "No prompts yet" : "No prompt has these words",
          systemImage: "text.bubble")
      }
    }
    .searchable(
      text: $filter, placement: .navigationBarDrawer(displayMode: .always),
      prompt: "Filter your prompts"
    )
    .autocorrectionDisabled()
    .textInputAutocapitalization(.never)
    .task {
      if !list.hasLoaded { await list.loadMore() }
    }
  }
}

private struct PromptRow: View {
  let prompt: SentPrompt

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    let images = prompt.images ?? []
    VStack(alignment: .leading, spacing: 4) {
      if !prompt.text.isEmpty {
        Text(verbatim: prompt.text)
          .foregroundStyle(Theme.text)
          .lineLimit(dynamicTypeSize.isAccessibilitySize ? 6 : 3)
          .multilineTextAlignment(.leading)
      }
      // A tap on an image must open the prompt, as on the rest of the row.
      ImageThumbnailRow(images: images, onOpen: { _ in })
        .allowsHitTesting(false)
        .accessibilityHidden(true)
      Text(prompt.atDate, format: timeFormat)
        .font(.footnote)
        .foregroundStyle(Theme.muted)
    }
    .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
    .contentShape(.rect)
    .accessibilityElement(children: .combine)
    .accessibilityValue(imageCount(images.count))
    .accessibilityHint("Goes to this prompt in the chat")
  }

  private var timeFormat: Date.FormatStyle {
    let time = Date.FormatStyle.dateTime.hour().minute()
    return Calendar.current.isDateInToday(prompt.atDate)
      ? time : time.day().month(.abbreviated).weekday(.abbreviated)
  }

  private func imageCount(_ count: Int) -> String {
    switch count {
    case 0: ""
    case 1: String(localized: "1 image")
    default: String(localized: "\(count) images")
    }
  }
}

private struct OlderPromptsSection: View {
  let isLoading: Bool
  let problem: String?
  /// `true` when the filter hides prompts. It knows only the loaded ones.
  let isFiltered: Bool
  let onLoad: () -> Void

  var body: some View {
    Section {
      Button(action: onLoad) {
        ZStack {
          if isLoading {
            ProgressView()
          } else {
            Text(problem == nil ? "Load older prompts" : "Try again")
          }
        }
        .frame(maxWidth: .infinity, minHeight: 32)
      }
      .disabled(isLoading)
    } footer: {
      if let problem {
        Text(verbatim: problem)
      } else if isFiltered {
        Text("The filter knows only the prompts that are loaded.")
      }
    }
    .themedRows()
  }
}
