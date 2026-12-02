const TOKEN_KEY = 'gfc_jwt'
// Legacy key from the token-paste login flow (pre-Phase 3). Read once for
// compatibility, then migrate on next setToken().
const LEGACY_KEY = 'gfc_admin_token'

export function getToken() {
  return localStorage.getItem(TOKEN_KEY) || localStorage.getItem(LEGACY_KEY) || ''
}

export function setToken(token: string) {
  localStorage.setItem(TOKEN_KEY, token)
  localStorage.removeItem(LEGACY_KEY)
}

export function removeToken() {
  localStorage.removeItem(TOKEN_KEY)
  localStorage.removeItem(LEGACY_KEY)
}
