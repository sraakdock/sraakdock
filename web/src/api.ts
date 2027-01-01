import type { components } from './api.gen'

type S = components['schemas']
export type App = S['App']
export type AppUpdate = S['AppUpdate']
export type Build = S['Build']
export type System = S['System']
export type Project = S['Project']
export type Registry = S['Registry']
export type Node = S['Node']
export type Metrics = S['Metrics']
export type AppMetrics = S['AppMetrics']
export type GitHubStatus = S['GitHubStatus']
export type GitHubManifest = S['GitHubManifest']
export type GitHubRepo = S['GitHubRepo']
export type RegistryStorage = S['RegistryStorage']
export type Runtime = S['Runtime']
export type Disk = S['Disk']
export type Image = S['Image']
export type Cleanup = S['Cleanup']

const KEY = 'sraakdock-token'
export const getToken = () => localStorage.getItem(KEY) ?? ''
export function setToken(token: string) {
    if (token) localStorage.setItem(KEY, token)
    else localStorage.removeItem(KEY)
    window.dispatchEvent(new Event('sraakdock-token'))
}

export async function api<T = unknown>(method: string, path: string, body?: unknown): Promise<T> {
    const headers: Record<string, string> = {}
    if (getToken()) headers.Authorization = `Bearer ${getToken()}`
    const form = body instanceof FormData
    if (body !== undefined && !form) headers['Content-Type'] = 'application/json'
    const res = await fetch(`/api/v1${path}`, {
        method,
        headers,
        body: body === undefined ? undefined : form ? body : JSON.stringify(body),
    })
    const data = await res.json().catch(() => ({ error: res.statusText }))
    if (res.status === 401 && path !== '/auth/login') setToken('')
    if (!res.ok) throw new Error(data.error ?? res.statusText)
    return data as T
}
export type DynamicStatus = S['DynamicStatus']
export type Databases = S['Databases']
export type Update = S['Update']
export type StackPreview = S['StackPreview']
export type ImportRequest = S['ImportRequest']
export type ImportStatus = S['ImportStatus']

// The address to show and open for an app: the domain all others redirect to, else its subdomain.
export function mainAddress(a: App) {
    const domain = a.redirectDomain || a.defaultDomain
    const secure = domain === a.defaultDomain ? a.subdomainSsl : a.domains.some((d) => d.domain === domain && d.ssl)
    return { domain, secure, url: `${secure ? 'https' : 'http'}://${domain}` }
}
