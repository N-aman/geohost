import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import AccountSecurityPanel from '../AccountSecurityPanel'

describe('AccountSecurityPanel', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('runs 2FA setup -> enable -> disable and lists active sessions', async () => {
    let enabled = false
    const toast = vi.fn()
    vi.spyOn(globalThis, 'fetch').mockImplementation((url, opts = {}) => {
      if (url === '/api/v1/account/2fa') {
        return Promise.resolve({
          ok: true,
          json: async () => ({ enabled, recovery_codes_remaining: enabled ? 8 : 0 }),
        })
      }
      if (url === '/api/v1/account/sessions' && (!opts.method || opts.method === 'GET')) {
        return Promise.resolve({
          ok: true,
          json: async () => ({
            sessions: [{ id: 'abcdef123456', created_at: '2026-12-30T00:00:00Z', expires_at: '2026-12-31T00:00:00Z', is_current: true }],
          }),
        })
      }
      if (url === '/api/v1/account/2fa/setup') {
        return Promise.resolve({
          ok: true,
          json: async () => ({
            secret: 'JBSWY3DPEHPK3PXP',
            otpauth_uri: 'otpauth://totp/GeoHost:a@b.test?secret=JBSWY3DPEHPK3PXP',
            recovery_codes: ['AAAAA-BBBBB'],
          }),
        })
      }
      if (url === '/api/v1/account/2fa/enable') {
        enabled = true
        return Promise.resolve({ ok: true, json: async () => ({ enabled: true }) })
      }
      if (url === '/api/v1/account/2fa/disable') {
        enabled = false
        return Promise.resolve({ ok: true, json: async () => ({ enabled: false }) })
      }
      return Promise.resolve({ ok: true, json: async () => ({}) })
    })

    render(<AccountSecurityPanel onToast={toast} />)

    expect(await screen.findByText('DISABLED')).toBeInTheDocument()
    expect(await screen.findByText(/abcdef123456/)).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /Enable 2FA/i }))
    expect(await screen.findByText('JBSWY3DPEHPK3PXP')).toBeInTheDocument()
    expect(screen.getByText('AAAAA-BBBBB')).toBeInTheDocument()

    fireEvent.change(screen.getByPlaceholderText('6-digit code'), { target: { value: '123456' } })
    fireEvent.click(screen.getByRole('button', { name: /Verify & Activate/i }))
    await waitFor(() => {
      expect(screen.getByText(/ENABLED \(8 recovery codes left\)/i)).toBeInTheDocument()
    })

    fireEvent.change(screen.getByPlaceholderText('6-digit or recovery code'), { target: { value: 'AAAAA-BBBBB' } })
    fireEvent.click(screen.getByRole('button', { name: /Disable 2FA/i }))
    await waitFor(() => {
      expect(screen.getByText('DISABLED')).toBeInTheDocument()
    })
  })
})
