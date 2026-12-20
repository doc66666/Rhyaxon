// Ports for services which have no public HTTP projection yet. Do not infer a
// direct conversation from a grant, a node name, or a private runtime mailbox.
export type Attachment = { id: string; name: string; bytes: number }
export type Conversation = { kind: "direct" | "nodes"; peer: string }
export type SharedSchedule = { title: string; next: number; task?: string; paused?: boolean }
export type Entry = {
  id: string
  at: number
  from: string
  mine: boolean
  text: string
  task?: string
  attachments?: Attachment[]
}
export type Knowledge = {
  id: string
  summary: string
  source: string
  adoptedBy: string[]
  lastUsed: number
  expiresAt?: number
}
export interface Collaboration {
  // Only already-authorized projections. Re-publish on grant changes.
  messages?(room: Conversation): readonly Entry[]
  send?(peer: string, text: string, files: readonly File[]): Promise<void>
  attachment?(room: Conversation, id: string): Promise<File>
  // Undefined means no schedule access. An authorized list can be empty.
  schedules?(peer: string): readonly SharedSchedule[] | undefined
  memory?(): readonly Knowledge[]
  forget?(id: string): Promise<void>
  // The transfer owner retains the checkpoint and verifies the final digest.
  resume?(peer: string, grantId: string): Promise<void>
  subscribe?(changed: () => void): () => void
}

// Replace this factory when providers are linked. No polling of guessed URLs.
export function collaboration(): Collaboration {
  return {}
}
