import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import AdminLogin from '../AdminLogin'

describe('AdminLogin 2FA flow', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('posts to /admin/login, reveals 2FA input on requires_2fa, and navigates to /admin', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce({
        ok: false,
        json: async () => ({ error: 'Two-factor authentication code required.', requires_2fa: true }),
      })
      .mockResolvedValueOnce({
        ok: true,
        json: async () => ({ id: 1, email: 'admin@geohost.site', is_admin: true }),
      })

    render(
      <MemoryRouter initialEntries={['/admin/login']}>
        <Routes>
          <Route path="/admin/login" element={<AdminLogin />} />
          <Route path="/admin" element={<div>Admin Console Loaded</div>} />
        </Routes>
      </MemoryRouter>
    )

    fireEvent.change(screen.getByPlaceholderText('admin@geohost.site'), { target: { value: 'admin@geohost.site' } })
    fireEvent.change(document.querySelector('input[type="password"]'), { target: { value: 'secretpass123' } })
    fireEvent.click(screen.getByRole('button', { name: /Authenticate Console/i }))

    const totpInput = await screen.findByPlaceholderText('123456')
    expect(totpInput).toBeInTheDocument()
    expect(fetchMock.mock.calls[0][0]).toBe('/admin/login')

    fireEvent.change(totpInput, { target: { value: '654321' } })
    fireEvent.click(screen.getByRole('button', { name: /Authenticate Console/i }))

    await waitFor(() => {
      expect(screen.getByText('Admin Console Loaded')).toBeInTheDocument()
    })
    const secondBody = JSON.parse(fetchMock.mock.calls[1][1].body)
    expect(secondBody.totp_code).toBe('654321')
  })
})
