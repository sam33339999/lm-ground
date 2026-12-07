import { CircleAlertIcon } from 'lucide-react'
import { useState, type FormEvent } from 'react'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'

import { Logo } from '@/components/logo'
import { api, type Bootstrap, type User } from './api'

export function Auth({ boot, onSignedIn }: { boot: Bootstrap; onSignedIn: (u: User) => void }) {
  const [mode, setMode] = useState<'login' | 'register'>(boot.has_users ? 'login' : 'register')
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      onSignedIn(await api<User>('POST', `/api/auth/${mode}`, { username, password }))
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex min-h-full items-center justify-center bg-muted p-4">
      <Card className="w-full max-w-sm">
        <form onSubmit={submit} className="contents">
          <CardHeader>
            <Logo className="mb-1 size-10" />
            <CardTitle className="text-lg">lm-ground</CardTitle>
            <CardDescription>
              {!boot.has_users
                ? '尚未有任何帳號。第一個註冊的帳號會成為管理員。'
                : mode === 'login'
                  ? '登入以使用 LLM 測試環境'
                  : '建立新帳號'}
            </CardDescription>
          </CardHeader>
          <CardContent>
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="username">帳號</FieldLabel>
                <Input id="username" value={username} onChange={(e) => setUsername(e.target.value)} autoFocus autoComplete="username" required />
              </Field>
              <Field>
                <FieldLabel htmlFor="password">密碼</FieldLabel>
                <Input
                  id="password"
                  type="password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
                  minLength={mode === 'register' ? 6 : undefined}
                  required
                />
              </Field>
              {error && (
                <Alert variant="destructive">
                  <CircleAlertIcon />
                  <AlertDescription>{error}</AlertDescription>
                </Alert>
              )}
            </FieldGroup>
          </CardContent>
          <CardFooter className="flex-col gap-2">
            <Button type="submit" className="w-full" disabled={busy}>
              {mode === 'login' ? '登入' : '註冊'}
            </Button>
            {boot.has_users && boot.allow_signup && (
              <Button
                type="button"
                variant="link"
                onClick={() => {
                  setMode(mode === 'login' ? 'register' : 'login')
                  setError('')
                }}
              >
                {mode === 'login' ? '沒有帳號？註冊' : '已有帳號？登入'}
              </Button>
            )}
          </CardFooter>
        </form>
      </Card>
    </div>
  )
}
