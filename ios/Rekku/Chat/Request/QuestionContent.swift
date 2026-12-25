import RekkuProtocol
import SwiftUI

/// One question with one choice. A tap on an option is the answer.
struct SingleChoiceContent: View {
  let question: Question
  let isEnabled: Bool
  let onChoose: (String) -> Void
  let onDeny: () -> Void

  var body: some View {
    Text(InlineMarkdown.attributed(question.question))
      .font(.headline)
      .foregroundStyle(Theme.strong)
      .accessibilityAddTraits(.isHeader)
    VStack(spacing: 10) {
      // Two options can have the same label.
      ForEach(question.options.enumerated(), id: \.offset) { _, option in
        Button {
          onChoose(option.label)
        } label: {
          OptionLabel(option: option)
        }
        .buttonStyle(OptionButtonStyle())
      }
      NoAnswerButton(action: onDeny)
    }
    .disabled(!isEnabled)
  }
}

/// Several questions, or one with several choices. The owner chooses first and then taps
/// **Answer**.
struct QuestionFormContent: View {
  let form: QuestionForm
  let isEnabled: Bool
  /// `false` while the card is new or its answer is on its way.
  let canEdit: Bool
  /// The height that the card can use. The keyboard makes it smaller.
  let maxHeight: CGFloat
  let scrollProxy: ScrollViewProxy
  let onAnswer: ([QuestionAnswer]) -> Void
  let onDeny: () -> Void

  /// The question whose text field has the keyboard.
  @FocusState private var focusedQuestion: Int?

  private struct FocusLayout: Equatable {
    let question: Int?
    let maxHeight: CGFloat
  }

  var body: some View {
    let hasSeveral = form.questions.count > 1
    VStack(alignment: .leading, spacing: 22) {
      // The questions of a request do not change.
      ForEach(form.questions.enumerated(), id: \.offset) { index, question in
        QuestionFields(
          form: form, index: index, question: question,
          // For a single question, the compose box takes the own words.
          hasTextField: hasSeveral && question.ownAnswer,
          position: hasSeveral ? "\(index + 1) of \(form.questions.count)" : nil,
          focusedQuestion: $focusedQuestion)
      }
    }
    .disabled(!canEdit)
    // SwiftUI moves a text field above the keyboard only once, and the card gets smaller after that.
    .task(id: FocusLayout(question: focusedQuestion, maxHeight: maxHeight)) {
      guard let focusedQuestion else { return }
      try? await Task.sleep(for: .milliseconds(50))
      guard !Task.isCancelled else { return }
      withAnimation(.smooth(duration: 0.2)) {
        scrollProxy.scrollTo(OwnWordsID(question: focusedQuestion), anchor: .center)
      }
    }
    VStack(spacing: 10) {
      Button {
        onAnswer(form.answers)
      } label: {
        VStack(spacing: 2) {
          Text("Answer")
          if hasSeveral, !form.isComplete {
            Text("\(form.completeCount) of \(form.questions.count) answered")
              .font(.caption)
          }
        }
      }
      .buttonStyle(CardButtonStyle(look: .prominent))
      .disabled(!form.isComplete)
      NoAnswerButton(action: onDeny)
    }
    .disabled(!isEnabled)
  }
}

private struct OwnWordsID: Hashable {
  let question: Int
}

private struct QuestionFields: View {
  let form: QuestionForm
  let index: Int
  let question: Question
  let hasTextField: Bool
  let position: String?
  let focusedQuestion: FocusState<Int?>.Binding

  var body: some View {
    let choice = form.choices[index]
    VStack(alignment: .leading, spacing: 10) {
      VStack(alignment: .leading, spacing: 2) {
        if let caption {
          Text(caption)
            .font(.caption.weight(.semibold))
            .foregroundStyle(Theme.muted)
        }
        Text(InlineMarkdown.attributed(question.question))
          .font(.headline)
          .foregroundStyle(Theme.strong)
          .accessibilityAddTraits(.isHeader)
        if question.multiple {
          Text("Choose one or more")
            .font(.subheadline)
            .foregroundStyle(Theme.muted)
        }
      }
      ForEach(question.options.enumerated(), id: \.offset) { _, option in
        let isChosen = choice.labels.contains(option.label)
        Button {
          form.toggle(option.label, of: index)
        } label: {
          HStack(alignment: .firstTextBaseline, spacing: 12) {
            ChoiceMark(isChosen: isChosen, isMultiple: question.multiple)
            OptionLabel(option: option)
          }
        }
        .buttonStyle(OptionButtonStyle(isChosen: isChosen))
        .accessibilityAddTraits(isChosen ? .isSelected : [])
      }
      if hasTextField {
        OwnWordsField(
          form: form, index: index, isMultiple: question.multiple,
          focusedQuestion: focusedQuestion
        )
        .id(OwnWordsID(question: index))
      }
    }
    .sensoryFeedback(.selection, trigger: choice.labels)
  }

  private var caption: String? {
    let parts = [position, question.header].compactMap(\.self)
    return parts.isEmpty ? nil : parts.joined(separator: " · ")
  }
}

/// The own words as one more option of a question.
private struct OwnWordsField: View {
  let form: QuestionForm
  let index: Int
  let isMultiple: Bool
  let focusedQuestion: FocusState<Int?>.Binding

  var body: some View {
    let choice = form.choices[index]
    // Not on the text baseline: a vertical text field reports a wrong one.
    HStack(spacing: 12) {
      Button {
        form.toggleText(of: index)
        if choice.text.isEmpty { focusedQuestion.wrappedValue = index }
      } label: {
        ChoiceMark(isChosen: choice.usesText, isMultiple: isMultiple)
          .padding(10)
          .contentShape(.rect)
      }
      .buttonStyle(.plain)
      .padding(-10)
      .accessibilityLabel("Answer in your own words")
      .accessibilityAddTraits(choice.usesText ? .isSelected : [])
      TextField(
        "Or answer in your own words",
        text: Binding(
          get: { form.choices[index].text }, set: { form.setText($0, of: index) }),
        prompt: Text("Or answer in your own words").foregroundStyle(Theme.soft),
        axis: .vertical
      )
      .lineLimit(1...4)
      .focused(focusedQuestion, equals: index)
    }
    .modifier(OptionBackground(isChosen: choice.usesText))
  }
}

private struct NoAnswerButton: View {
  let action: () -> Void

  var body: some View {
    Button(role: .destructive, action: action) {
      Text("Do not answer")
        .fontWeight(.semibold)
        .foregroundStyle(Theme.failure)
        .frame(maxWidth: .infinity, minHeight: 44)
        .contentShape(.rect)
    }
    .buttonStyle(.borderless)
  }
}

private struct OptionLabel: View {
  let option: QuestionOption

  var body: some View {
    VStack(alignment: .leading, spacing: 2) {
      Text(option.label)
        .foregroundStyle(Theme.strong)
      if let description = option.description, !description.isEmpty {
        Text(description)
          .font(.subheadline)
          .foregroundStyle(Theme.soft)
      }
    }
    .multilineTextAlignment(.leading)
    .frame(maxWidth: .infinity, alignment: .leading)
  }
}

private struct ChoiceMark: View {
  let isChosen: Bool
  let isMultiple: Bool

  var body: some View {
    Image(systemName: symbolName)
      .foregroundStyle(isChosen ? Theme.accent : Theme.soft)
      .imageScale(.large)
      .accessibilityHidden(true)
  }

  private var symbolName: String {
    if isMultiple { return isChosen ? "checkmark.square.fill" : "square" }
    return isChosen ? "checkmark.circle.fill" : "circle"
  }
}

private struct OptionButtonStyle: ButtonStyle {
  var isChosen = false

  func makeBody(configuration: Configuration) -> some View {
    configuration.label
      .modifier(OptionBackground(isChosen: isChosen))
      .opacity(configuration.isPressed ? 0.7 : 1)
  }
}

private struct OptionBackground: ViewModifier {
  let isChosen: Bool

  @Environment(\.isEnabled) private var isEnabled

  func body(content: Content) -> some View {
    content
      .padding(.horizontal, 16)
      .padding(.vertical, 12)
      .frame(maxWidth: .infinity, minHeight: 50, alignment: .leading)
      .background(Theme.raised, in: .rect(cornerRadius: 12))
      .overlay {
        RoundedRectangle(cornerRadius: 12)
          .strokeBorder(Theme.accent, lineWidth: isChosen ? 1.5 : 0)
      }
      .contentShape(.rect(cornerRadius: 12))
      .opacity(isEnabled ? 1 : 0.4)
  }
}
