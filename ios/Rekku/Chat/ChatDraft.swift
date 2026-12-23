import Foundation
import Observation
import RekkuProtocol

/// What goes to the agent with one prompt.
struct PromptContent: Equatable, Sendable {
  var text: String
  var images: [ChatImage] = []

  var isEmpty: Bool { text.isEmpty && images.isEmpty }
}

/// What the owner wrote for one agent and did not send: the text and the images of the compose box,
/// and the answers in the request cards.
@MainActor
@Observable
final class ChatDraft {
  /// The text of the compose box, without the words of a running dictation.
  var typed: String
  /// What a running dictation has heard. Each new result replaces all of it.
  var spoken = ""
  /// The images of the next prompt. They stay here while a request is open, because Chasm takes
  /// only text as an answer.
  private(set) var images: [DraftImage] = []
  /// The answers to the open requests that need more than one tap.
  private(set) var forms: [RequestID: QuestionForm] = [:]

  @ObservationIgnored private let imageStore: ImageStore?

  /// The most images that Chasm takes with one prompt.
  nonisolated static let maxImages = 10

  init(_ typed: String = "", imageStore: ImageStore? = nil) {
    self.typed = typed
    self.imageStore = imageStore
  }

  /// The typed text and then the spoken text.
  var text: String {
    if spoken.isEmpty { return typed }
    if typed.allSatisfy(\.isWhitespace) { return spoken }
    return typed.last?.isWhitespace == true ? typed + spoken : "\(typed) \(spoken)"
  }

  /// The text that a send button sends.
  var trimmedText: String {
    text.trimmingCharacters(in: .whitespacesAndNewlines)
  }

  var hasText: Bool { !trimmedText.isEmpty }

  /// Makes the spoken text a part of the typed text, so that the owner can edit it.
  func keepSpoken() {
    typed = text
    spoken = ""
  }

  /// The images stay.
  func clearText() {
    typed = ""
    spoken = ""
  }

  /// Puts back what was not sent. What the owner wrote or added in the meantime stays.
  func restore(_ unsent: PromptContent) {
    if !unsent.text.isEmpty {
      typed = typed.allSatisfy(\.isWhitespace) ? unsent.text : "\(unsent.text)\n\(typed)"
    }
    images.insert(contentsOf: unsent.images.map(DraftImage.init(uploaded:)), at: 0)
  }

  /// Makes a form for each open request that needs one. When a request closes, its form goes away
  /// and the own words in it that no answer took go into the compose box.
  func updateForms(for requests: [OpenRequest], isAnswered: (RequestID) -> Bool) {
    for (id, form) in forms where !requests.contains(where: { $0.request == id }) {
      if !isAnswered(id) { form.isSent = false }
      restore(PromptContent(text: form.unsentText))
      forms[id] = nil
    }
    for request in requests {
      guard let questions = request.formQuestions, forms[request.request]?.questions != questions
      else { continue }
      if let old = forms[request.request] { restore(PromptContent(text: old.unsentText)) }
      forms[request.request] = QuestionForm(questions: questions)
    }
  }

  // MARK: - Images

  /// The images in the form that a prompt needs. `nil` when they cannot go out now: one is not
  /// ready, or there are too many.
  var readyImages: [ChatImage]? {
    guard surplusImages == 0 else { return nil }
    let ready = images.compactMap(\.uploaded)
    return ready.count == images.count ? ready : nil
  }

  var hasFailedImage: Bool { images.contains(where: \.hasFailed) }

  /// How many images the owner must remove. A failed prompt can put its images back when the box has
  /// some already.
  var surplusImages: Int { max(images.count - Self.maxImages, 0) }

  var freeImagePlaces: Int { max(Self.maxImages - images.count, 0) }

  /// Adds images up to the limit. Returns `false` when it left some out.
  func addImages(_ loads: [@Sendable () async throws -> PickedImage]) -> Bool {
    let added = loads.prefix(freeImagePlaces)
    images += added.map { DraftImage(store: imageStore, load: $0) }
    return added.count == loads.count
  }

  func remove(_ image: DraftImage) {
    image.cancel()
    images.removeAll { $0 === image }
  }

  func removeAllImages() {
    for image in images { image.cancel() }
    images = []
  }
}

/// Keeps the unsent text and images for each agent, and for the next new one, while the app runs.
@MainActor
final class DraftStore {
  /// The first prompt in the sheet **New agent**.
  let newAgent: ChatDraft
  private let imageStore: ImageStore?
  private var drafts: [AgentID: ChatDraft] = [:]

  init(imageStore: ImageStore? = nil) {
    self.imageStore = imageStore
    newAgent = ChatDraft(imageStore: imageStore)
  }

  func draft(for agent: AgentID) -> ChatDraft {
    if let draft = drafts[agent] { return draft }
    let draft = ChatDraft(imageStore: imageStore)
    drafts[agent] = draft
    return draft
  }

  /// Uploads the images again that failed without a connection.
  func connectionDidReturn() {
    for draft in allDrafts {
      for image in draft.images { image.connectionDidReturn() }
    }
  }

  func removeAllImages() {
    for draft in allDrafts { draft.removeAllImages() }
  }

  private var allDrafts: [ChatDraft] { drafts.values + [newAgent] }
}
