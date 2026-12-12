export type Session = Record<string, any>
export interface Rails {
  session(cookieHeader: string | undefined): Promise<Session | null>
  railsSessionId(cookieHeader: string | undefined): number | null
  railsUserId<T>(cookieHeader: string | undefined, userOf: (sessionId: number) => T | Promise<T>): Promise<T | null>
  deviseUserId(session: Session | null, scope: string, salt: (id: any) => string | null | Promise<string | null>): Promise<any>
  verifyCsrf(
    request: { method: string; path: string; headers: Record<string, string | string[] | undefined>; token?: string },
    session: Session | null
  ): boolean
  cacheRead(key: string): Promise<any>
  cacheWrite(key: string, value: unknown, ttlSeconds?: number): Promise<void>
  cacheDelete(key: string): Promise<void>
  cacheIncrement(key: string, by?: number, ttlSeconds?: number): Promise<number>
  decodeEntry(raw: Buffer): any
  encodeEntry(value: unknown, ttlSeconds?: number): Buffer
}
export function open(path: string, options?: { redis?: unknown; now?: () => number }): Rails
export function createRails(config: object, options?: { redis?: unknown; now?: () => number }): Rails
export function marshalLoad(data: Buffer): any
export function marshalDump(value: unknown): Buffer
