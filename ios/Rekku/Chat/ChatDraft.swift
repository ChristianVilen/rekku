import Foundation
import Observation
import RekkuProtocol

/// What the owner wrote for one agent and did not send: the text, the images, and the files of the
/// compose box, and the answers in the request cards.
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
  /// The attachments from the Mac that the phone cannot show. They go out like the images.
  private(set) var files: [DraftFile] = []
  /// The answers to the open requests that need more than one tap.
  private(set) var forms: [RequestID: QuestionForm] = [:]

  @ObservationIgnored private let imageStore: ImageStore?

  /// The most images that Chasm takes with one prompt.
  nonisolated static let maxImages = 10
  /// The most images and files together.
  nonisolated static let maxAttachments = 20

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

  var hasAttachments: Bool { !images.isEmpty || !files.isEmpty }

  /// Makes the spoken text a part of the typed text, so that the owner can edit it.
  func keepSpoken() {
    typed = text
    spoken = ""
  }

  /// The images and the files stay.
  func clearText() {
    typed = ""
    spoken = ""
  }

  /// Puts back what was not sent. What the owner wrote or added in the meantime stays.
  func restore(_ unsent: PromptContent, localImages: [DraftImage] = []) {
    if !unsent.text.isEmpty {
      typed = typed.allSatisfy(\.isWhitespace) ? unsent.text : "\(unsent.text)\n\(typed)"
    }
    images.insert(contentsOf: unsent.images.map(DraftImage.init(uploaded:)) + localImages, at: 0)
    files.insert(contentsOf: unsent.files.filter { !files.contains($0) }, at: 0)
  }

  /// Adds the text and the images of `other`, which keeps them. Not its files, because the server
  /// knows a file only for its own agent.
  func addCopy(of other: ChatDraft) {
    if other.hasText { typed = hasText ? "\(typed)\n\(other.trimmedText)" : other.trimmedText }
    for image in other.images { image.joinBox() }
    images += other.images
  }

  // MARK: - Share with the Mac

  /// What the Mac can have. An image joins when it is uploaded.
  var sharedContent: PromptContent {
    PromptContent(text: text, images: images.compactMap(\.uploaded), files: files)
  }

  /// The images that the Mac cannot have yet.
  var localImages: [DraftImage] { images.filter { $0.uploaded == nil } }

  /// Replaces `sharedContent`. The local images stay.
  func show(_ content: PromptContent) {
    if typed != content.text { typed = content.text }
    // The same object for the same image, because it has the preview.
    var known = images.filter { $0.uploaded != nil }
    let shared = content.images.map { image in
      guard let index = known.firstIndex(where: { $0.uploaded?.id == image.id }) else {
        return DraftImage(uploaded: image)
      }
      return known.remove(at: index)
    }
    images = shared + localImages
    files = content.files
  }

  // MARK: - Forms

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

  var freeImagePlaces: Int {
    max(min(Self.maxImages, Self.maxAttachments - files.count) - images.count, 0)
  }

  /// Adds images up to the limit. Returns `false` when it left some out.
  func addImages(_ loads: [@Sendable () async throws -> PickedImage]) -> Bool {
    let added = loads.prefix(freeImagePlaces)
    images += added.map { DraftImage(store: imageStore, load: $0) }
    return added.count == loads.count
  }

  func remove(_ image: DraftImage) {
    image.leaveBox()
    images.removeAll { $0 === image }
  }

  func removeAllImages() {
    for image in images { image.leaveBox() }
    images = []
  }

  // MARK: - Files

  func remove(_ file: DraftFile) {
    files.removeAll { $0.file == file.file }
  }

  func removeAttachments() {
    removeAllImages()
    files = []
  }
}

/// Keeps what the owner wrote for each agent of one Mac, and for the next new one, while the app
/// runs. The Mac shares all of it, except the draft of the next new agent.
@MainActor
final class DraftStore {
  /// The first prompt in the sheet **New agent**.
  let newAgent: ChatDraft
  private let connection: ServerConnection
  private let imageStore: ImageStore?
  private var composers: [AgentID: ComposeModel] = [:]
  private var connectionTask: Task<Void, Never>?

  init(connection: ServerConnection, imageStore: ImageStore?) {
    self.connection = connection
    self.imageStore = imageStore
    newAgent = ChatDraft(imageStore: imageStore)
    connectionTask = Task { [weak self] in
      for await isReady in Observations({ @MainActor in connection.isReady }) where isReady {
        self?.saveNow()
      }
    }
  }

  func composer(for agent: AgentID) -> ComposeModel {
    if let composer = composers[agent] { return composer }
    let composer = ComposeModel(agent: agent, connection: connection, imageStore: imageStore)
    composers[agent] = composer
    return composer
  }

  /// Uploads the images again that failed without a connection.
  func connectionDidReturn() {
    for draft in allDrafts {
      for image in draft.images { image.connectionDidReturn() }
    }
  }

  /// Saves the changes that the Mac does not have yet. Without a connection, they wait for one.
  func saveNow() {
    for composer in composers.values { composer.saveNow() }
  }

  /// Ends all work, because the app does not use this Mac any more.
  func close() {
    connectionTask?.cancel()
    // First, or the empty drafts would go to the Mac.
    for composer in composers.values { composer.stop() }
    for draft in allDrafts { draft.removeAllImages() }
  }

  private var allDrafts: [ChatDraft] { composers.values.flatMap(\.boxes) + [newAgent] }
}
