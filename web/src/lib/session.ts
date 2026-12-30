import type { CreateRequest } from '../api/types'
import type { FormState } from './form'

// Kept in memory only: requests can hold headers and cookies, which must not
// reach the URL or the browser storage.
const requests = new Map<string, CreateRequest>()
let draft: FormState | null = null

export const rememberRequest = (group: string, request: CreateRequest) => requests.set(group, request)
export const requestOf = (group: string) => requests.get(group)

/** Hands a prefilled form to the home screen. */
export const setDraft = (form: FormState) => {
  draft = form
}
export const peekDraft = () => draft
export const clearDraft = () => {
  draft = null
}
