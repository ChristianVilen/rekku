import Observation
import RekkuProtocol
import SwiftUI

/// What a send does on a screen, and if it can go out now. The screen makes a new one for each event,
/// so that it never has old values.
struct SendTarget {
  var meaning = ComposeMeaning.prompt
  let canSend: Bool
  /// A number that changes with the open requests. A closure, because a send after dictation needs
  /// the value of that moment and not the one of the last redraw.
  var requestChanges: () -> Int = { 0 }
  /// Returns `false` when nothing went out.
  let submit: (ComposeMeaning, PromptMode) -> Bool
}

/// The dictation of one text box, and what follows it: the text stays, the owner edits it, or it
/// goes out. A send waits for the last words, and a prompt also for its images.
///
/// The screen that sends has the modifier `dictationEvents(of:target:)`.
@MainActor
@Observable
final class DictationController {
  let dictator: SpeechDictator
  /// The content of the text box.
  private(set) var draft: ChatDraft

  /// `true` while the owner holds the mic button.
  var isHolding = false
  /// Goes up when the text field must get the keyboard.
  private(set) var focusRequests = 0

  fileprivate private(set) var startTaps = 0
  fileprivate private(set) var stopTaps = 0
  fileprivate private(set) var lockTaps = 0

  /// What happens when the last words of a dictation are in the draft.
  private enum Next {
    case keepText
    case edit
    case send(Order)
  }

  private struct Order {
    let meaning: ComposeMeaning
    let mode: PromptMode
    /// The number at the tap or release. When it is different at the end, a request came or went in
    /// the meantime, and the text stays.
    let requestChanges: Int
    /// `true` for a hold. Without a word, it must not send images that the owner only prepared.
    let needsText: Bool
  }

  /// What the waiting prompt looks at.
  fileprivate struct SendCondition: Equatable {
    let meaning: ComposeMeaning
    let canSend: Bool
    let hasReadyImages: Bool
    let hasFailedImage: Bool
  }

  @ObservationIgnored private var next = Next.keepText
  /// Comes into the box when the last words of the running dictation are in `draft`.
  @ObservationIgnored private var nextDraft: ChatDraft?
  /// `requestChanges` at the start of the hold. `nil` when the release must not send.
  private var changesAtHoldStart: Int?
  /// A dictated prompt that goes out by itself when its images are ready.
  private var waitingOrder: Order?
  @ObservationIgnored private var waitTask: Task<Void, Never>?

  /// As long as the outbox tries to send an action.
  private static let longestWait: Duration = .seconds(60)

  init(draft: ChatDraft, dictator: SpeechDictator = SpeechDictator()) {
    self.draft = draft
    self.dictator = dictator
  }

  var isWaitingForImages: Bool { waitingOrder != nil }

  /// Puts another content into the box, for example the edit of a queued prompt. A running
  /// dictation ends, and its words stay in the old content.
  func show(_ draft: ChatDraft) {
    guard draft !== self.draft else {
      nextDraft = nil
      return
    }
    stopWaiting()
    nextDraft = draft
    finishQuietly()
    showNextDraft()
  }

  private func showNextDraft() {
    guard !dictator.isActive, let nextDraft else { return }
    draft = nextDraft
    self.nextDraft = nil
  }

  // MARK: - Dictation

  func start(contextualStrings: [String]) {
    stopWaiting()
    next = .keepText
    startTaps += 1
    dictator.start(into: draft, contextualStrings: contextualStrings)
  }

  /// Without a `target`, the release only keeps the text.
  func beginHold(for target: SendTarget?, contextualStrings: [String]) {
    isHolding = true
    changesAtHoldStart = target?.meaning == .prompt ? target?.requestChanges() : nil
    start(contextualStrings: contextualStrings)
  }

  /// The dictation goes on without the finger.
  func lockHold() {
    isHolding = false
    lockTaps += 1
  }

  func releaseHold(for target: SendTarget?) {
    guard let target, target.canSend, sendsOnRelease(to: target) else {
      finish(then: .keepText)
      return
    }
    finish(
      then: .send(
        Order(
          meaning: .prompt, mode: .steer, requestChanges: target.requestChanges(),
          needsText: true)))
  }

  /// `true` when no request was open at any time during the hold. With a request, the release must
  /// not send: the owner did not tap a button that says "Deny" or "Answer".
  func sendsOnRelease(to target: SendTarget?) -> Bool {
    guard let target, let changesAtHoldStart else { return false }
    return target.meaning == .prompt && changesAtHoldStart == target.requestChanges()
      && imagesCanBecomeReady
  }

  /// Finishes the dictation and keeps the text.
  func stop() {
    finish(then: .keepText)
  }

  /// Drops the spoken words.
  func cancel() {
    isHolding = false
    stopTaps += 1
    next = .keepText
    dictator.cancel()
  }

  /// Finishes the dictation, and then the text field gets the keyboard.
  func edit() {
    if dictator.isActive {
      finish(then: .edit)
    } else {
      focusRequests += 1
    }
  }

  /// The owner wants to change the text, so nothing goes out by itself.
  func fieldDidGetFocus() {
    stopWaiting()
    if dictator.isActive { finishQuietly() }
  }

  /// The screen goes away. The spoken words stay in the draft.
  func screenDidDisappear() {
    stopWaiting()
    finishQuietly()
  }

  private func finishQuietly() {
    isHolding = false
    next = .keepText
    dictator.finish()
  }

  private func finish(then next: Next) {
    isHolding = false
    stopTaps += 1
    self.next = next
    if case .send = next {
      dictator.finish(toSend: true)
    } else {
      dictator.finish()
    }
  }

  fileprivate func dictationDidEnd(target: SendTarget) {
    let next = next
    self.next = .keepText
    defer { showNextDraft() }
    switch next {
    case .keepText:
      break
    case .edit:
      focusRequests += 1
    case .send(let order):
      // In any other state, the text can miss words.
      guard dictator.state == .idle, target.canSend, target.meaning == order.meaning,
        target.requestChanges() == order.requestChanges, draft.hasText || !order.needsText
      else { return }
      if order.meaning.takesAttachments, draft.readyImages == nil, imagesCanBecomeReady {
        waitForImages(order)
      } else {
        submit(order, to: target)
      }
    }
  }

  // MARK: - Send

  /// `false` while a send already waits for the last words, and while an image stops the prompt.
  /// During a dictation, the prompt waits for its images by itself.
  func canTakeSend(as meaning: ComposeMeaning) -> Bool {
    guard !dictator.isFinishing else { return false }
    return !meaning.takesAttachments || draft.readyImages != nil
      || (dictator.isActive && imagesCanBecomeReady)
  }

  /// Sends at once, or after the running dictation.
  func send(_ mode: PromptMode, to target: SendTarget) {
    guard target.canSend, canTakeSend(as: target.meaning) else { return }
    let order = Order(
      meaning: target.meaning, mode: mode, requestChanges: target.requestChanges(),
      needsText: false)
    if dictator.isActive {
      finish(then: .send(order))
    } else {
      submit(order, to: target)
    }
  }

  private func submit(_ order: Order, to target: SendTarget) {
    guard target.submit(order.meaning, order.mode) else { return }
    stopWaiting()
    // The owner checked the text, so the message about it can go.
    if case .incomplete = dictator.state { dictator.clearError() }
  }

  // MARK: - Images

  /// `false` when an image failed or there are too many. Only the owner can change that.
  private var imagesCanBecomeReady: Bool {
    !draft.hasFailedImage && draft.surplusImages == 0
  }

  private func waitForImages(_ order: Order) {
    waitingOrder = order
    waitTask = Task {
      try? await Task.sleep(for: Self.longestWait)
      if !Task.isCancelled { waitingOrder = nil }
    }
  }

  /// The dictated prompt does not go out by itself any more. It stays in the box.
  func stopWaiting() {
    waitTask?.cancel()
    waitTask = nil
    waitingOrder = nil
  }

  fileprivate func condition(of target: SendTarget) -> SendCondition {
    SendCondition(
      meaning: target.meaning, canSend: target.canSend, hasReadyImages: draft.readyImages != nil,
      hasFailedImage: draft.hasFailedImage)
  }

  /// Sends the waiting prompt when its images are ready. A request that came or went, or an image
  /// that failed, ends the wait. Then the text and the images stay in the box.
  fileprivate func sendWaitingPrompt(to target: SendTarget) {
    guard let order = waitingOrder else { return }
    guard target.meaning == order.meaning, target.requestChanges() == order.requestChanges,
      imagesCanBecomeReady
    else {
      stopWaiting()
      return
    }
    guard target.canSend, draft.readyImages != nil else { return }
    submit(order, to: target)
  }
}

extension View {
  /// Lets `dictation` send to `target` when the dictation ends and when the images are ready.
  func dictationEvents(of dictation: DictationController, target: SendTarget) -> some View {
    modifier(DictationEvents(dictation: dictation, target: target))
  }
}

/// `onChange` runs after the redraw, so `target` has the values of the moment when the dictation
/// ended.
private struct DictationEvents: ViewModifier {
  let dictation: DictationController
  let target: SendTarget

  func body(content: Content) -> some View {
    content
      .onChange(of: dictation.condition(of: target)) { dictation.sendWaitingPrompt(to: target) }
      .onChange(of: dictation.dictator.isListening) { _, isListening in
        // The dictation can end during a hold, for example with a phone call.
        if !isListening { dictation.isHolding = false }
      }
      .onChange(of: dictation.dictator.isActive) { _, isActive in
        if !isActive { dictation.dictationDidEnd(target: target) }
      }
      .sensoryFeedback(.impact(weight: .medium), trigger: dictation.startTaps)
      .sensoryFeedback(.impact(weight: .light), trigger: dictation.stopTaps)
      .sensoryFeedback(.impact(weight: .medium), trigger: dictation.lockTaps)
  }
}
