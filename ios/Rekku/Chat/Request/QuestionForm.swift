import Observation
import RekkuProtocol

/// What the owner chose and wrote for the questions of one request, until **Answer** sends it.
@MainActor
@Observable
final class QuestionForm {
  struct Choice: Equatable {
    var labels: Set<String> = []
    var text = ""
    /// The own words are one more option. They can be there and not be chosen.
    var usesText = false

    fileprivate var trimmedText: String {
      text.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var isComplete: Bool {
      !labels.isEmpty || (usesText && !trimmedText.isEmpty)
    }
  }

  let questions: [Question]
  /// One choice for each question.
  private(set) var choices: [Choice]
  /// `true` after `answers` went out.
  var isSent = false

  init(questions: [Question]) {
    self.questions = questions
    choices = Array(repeating: Choice(), count: questions.count)
  }

  func toggle(_ label: String, of index: Int) {
    if questions[index].multiple {
      if choices[index].labels.remove(label) == nil { choices[index].labels.insert(label) }
    } else {
      choices[index].labels = [label]
      choices[index].usesText = false
    }
  }

  func toggleText(of index: Int) {
    setUsesText(questions[index].multiple ? !choices[index].usesText : true, of: index)
  }

  func setText(_ text: String, of index: Int) {
    guard text != choices[index].text else { return }
    choices[index].text = text
    setUsesText(!choices[index].trimmedText.isEmpty, of: index)
  }

  private func setUsesText(_ usesText: Bool, of index: Int) {
    choices[index].usesText = usesText
    if usesText, !questions[index].multiple { choices[index].labels = [] }
  }

  var completeCount: Int {
    choices.count(where: \.isComplete)
  }

  var isComplete: Bool {
    completeCount == choices.count
  }

  /// One answer for each question, with the labels in the order of the options.
  var answers: [QuestionAnswer] {
    zip(questions, choices).map { question, choice in
      QuestionAnswer(
        labels: question.options.map(\.label).filter(choice.labels.contains),
        text: choice.usesText && !choice.trimmedText.isEmpty ? choice.trimmedText : nil)
    }
  }

  /// The own words that did not go out. Without `isSent`, these are all of them.
  var unsentText: String {
    choices.filter { !isSent || !$0.usesText }
      .map(\.trimmedText)
      .filter { !$0.isEmpty }
      .joined(separator: "\n")
  }
}

extension OpenRequest {
  /// The question, when the request has only one and the owner can choose only one option. Then a
  /// tap on the option is the answer.
  var singleChoice: Question? {
    guard let questions, questions.count == 1, !questions[0].multiple else { return nil }
    return questions[0]
  }

  /// The questions, when the owner chooses first and then taps **Answer**.
  var formQuestions: [Question]? {
    guard kind == .question, let questions, !questions.isEmpty, singleChoice == nil else {
      return nil
    }
    return questions
  }
}
