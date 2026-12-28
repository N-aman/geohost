# Runbook: Secret & Key Rotation

1. **Tenant app secrets:** Use **Project → Env Vars → Emergency Secret Rotation** (re-encrypts atomically with AES-256-GCM and triggers auto-redeploy).
2. **API tokens (`gh_live_...`):** Mint a replacement token in **Settings → API Tokens**, update CI/CLI, then revoke the old token immediately.
3. **Platform encryption key (`GEOHOST_ENCRYPTION_KEY`):**
   - Stop `geohost` briefly, back up `/srv/geohost/data/geohost.db` first.
   - Re-encrypt all rows in `project_env_vars` and `users.github_access_token_enc` before swapping the key in `/srv/geohost/.env`.
4. **Discord alert webhook:** Update `GEOHOST_ALERT_WEBHOOK_URL` in `/srv/geohost/.env`, restart `geohost`, click **Send Test Alert** in **Admin → System Health**.
5. **Backblaze B2 application key:** Rotate key in B2 console, update `/srv/geohost/.env`, run a test replication via `geohost-replicate`, confirm new object arrives.
6. **Never** echo `.env` values or commit keys/certs into Git.
