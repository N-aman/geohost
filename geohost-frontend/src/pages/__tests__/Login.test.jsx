import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import Login from '../Login'

describe('Login 2FA challenge', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('reveals 2FA input when backend returns requires_2fa and signs in with code', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation((url, opts) => {
      if (url === '/me') {
        return Promise.resolve({ ok: false, json: async () => ({}) })
      }
      if (url === '/auth/google/client-id') {
        return Promise.resolve({ ok: true, json: async () => ({ client_id: '' }) })
      }
      if (url === '/login') {
        const body = JSON.parse(opts.body)
        if (!body.totp_code) {
          return Promise.resolve({
            ok: false,
            text: async () => JSON.stringify({ error: 'Two-factor authentication code required.', requires_2fa: true }),
          })
        }
        return Promise.resolve({
          ok: true,
          text: async () => JSON.stringify({ id: 7, email: 'alice@example.test', is_admin: false }),
        })
      }
      return Promise.resolve({ ok: false, text: async () => '{}' })
    })

    render(
      <MemoryRouter initialEntries={['/login']}>
        <Routes>
          <Route path="/login" element={<Login />} />
          <Route path="/dashboard" element={<div>User Dashboard</div>} />
        </Routes>
      </MemoryRouter>
    )

    const submitBtn = screen.getByRole('button', { name: /Sign In →/i })
    await waitFor(() => expect(submitBtn).not.toBeDisabled())
    fireEvent.change(document.querySelector('input[type="email"]'), { target: { value: 'alice@example.test' } })
    fireEvent.change(document.querySelector('input[type="password"]'), { target: { value: 'password123' } })
    fireEvent.click(submitBtn)

    const totpInput = await screen.findByPlaceholderText('123456')
    fireEvent.change(totpInput, { target: { value: '112233' } })
    fireEvent.click(screen.getByRole('button', { name: /Sign In →/i }))

    await waitFor(() => {
      expect(screen.getByText('User Dashboard')).toBeInTheDocument()
    })
    expect(fetchMock).toHaveBeenCalledWith('/login', expect.objectContaining({ method: 'POST' }))
  })
})
