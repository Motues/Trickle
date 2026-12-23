import { reactive } from 'vue'
import { api } from '../api/client'
import type { AuthStatus, User } from '../api/types'

export interface AuthState {
  /** False until `/api/auth/status` has answered (successfully or not). */
  ready: boolean
  authenticated: boolean
  hasUsers: boolean
  user: User | null
}

const state = reactive<AuthState>({
  ready: false,
  authenticated: false,
  hasUsers: true,
  user: null,
})

let statusPromise: Promise<void> | null = null

function applyStatus(status: AuthStatus): void {
  state.authenticated = status.authenticated
  state.hasUsers = status.hasUsers
  state.user = status.user ?? null
}

function reset(): void {
  state.authenticated = false
  state.user = null
  state.ready = true
}

/** Loads the session status once; later calls share the in-flight promise. */
function init(force = false): Promise<void> {
  if (statusPromise && !force) return statusPromise
  statusPromise = (async () => {
    try {
      applyStatus(await api.authStatus())
    } catch {
      reset()
    } finally {
      state.ready = true
      statusPromise = null
    }
  })()
  return statusPromise
}

async function login(username: string, password: string): Promise<void> {
  await api.login(username, password)
  applyStatus(await api.authStatus())
  state.ready = true
}

async function logout(): Promise<void> {
  try {
    await api.logout()
  } finally {
    reset()
  }
}

/**
 * Revokes every session of the account, including this browser. The local
 * state is only cleared after the server confirms, so a failed request leaves
 * the user signed in and able to retry.
 */
async function logoutAll(): Promise<void> {
  await api.logoutAll()
  reset()
}

/** Replaces the cached user after a profile change (e.g. a rename). */
function setUser(user: User): void {
  state.user = user
}

export const auth = {
  state,
  init,
  login,
  logout,
  logoutAll,
  reset,
  setUser,
}
