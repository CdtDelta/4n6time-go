import { useState, useEffect, useRef } from 'react'
import { ConnectPostgres, CreatePostgresDatabase, CheckPostgresTarget, CancelPostgresConnect, GetOpenFailure, GetPostgresHost } from '../../wailsjs/go/app/App'

// The fields as the dialog first shows them after startup. The first open
// then replaces the host with the default PostgreSQL hostname from Settings
// (loadDefaultHost). Reset restores these, the same way. Later opens keep
// whatever the fields last held.
const INITIAL_FIELDS = {
  host: 'localhost',
  port: '5432',
  dbName: '',
  user: '',
  password: '',
  sslMode: 'prefer',
}

// isLocalHost reports whether host names this machine, where an unencrypted
// connection never leaves it.
function isLocalHost(host) {
  const h = host.trim().toLowerCase()
  return h === '' || h === 'localhost' || h === '::1' || h === '[::1]' || /^127\./.test(h)
}

// sslModeWarning returns the line shown under SSL Mode, or '' for none.
function sslModeWarning(host, sslMode) {
  if (isLocalHost(host)) return ''
  if (sslMode === 'disable') {
    return `With "disable", the password and the evidence are sent to ${host.trim()} unencrypted.`
  }
  if (sslMode === 'prefer') {
    return `With "prefer", the connection to ${host.trim()} is unencrypted if the server does not offer TLS. Use "require" or stricter to rule that out.`
  }
  return ''
}

function PostgresDialog({ visible, mode = 'connect', onConnect, onPush, onFailure, onClose }) {
  const [host, setHost] = useState(INITIAL_FIELDS.host)
  const [port, setPort] = useState(INITIAL_FIELDS.port)
  const [dbName, setDbName] = useState(INITIAL_FIELDS.dbName)
  const [user, setUser] = useState(INITIAL_FIELDS.user)
  const [password, setPassword] = useState(INITIAL_FIELDS.password)
  const [sslMode, setSslMode] = useState(INITIAL_FIELDS.sslMode)
  // busy is the attempt in progress: 'connect', 'create', or null. Only that
  // button shows its busy label; the other is disabled with its normal label.
  const [busy, setBusy] = useState(null)
  const loading = busy !== null
  // otherTables is set when the named database holds another program's
  // tables and no timeline: { action: 'create' | 'push', count, names }. The
  // dialog then asks before any 4n6time table is added to it.
  const [otherTables, setOtherTables] = useState(null)
  const locked = loading || otherTables !== null
  const sslWarning = sslModeWarning(host, sslMode)
  // error is the main inline error line. errorDetail is the raw error text
  // shown beneath it, muted, when error holds the plain-language message.
  const [error, setError] = useState('')
  const [errorDetail, setErrorDetail] = useState('')

  const showError = (main, detail = '') => {
    setError(main)
    setErrorDetail(detail)
  }

  const loadDefaultHost = () => {
    GetPostgresHost()
      .then(h => setHost(h || INITIAL_FIELDS.host))
      .catch(() => {})
  }

  // Only the first open loads the Settings default host; later opens keep the
  // host last in the field, like the other fields.
  const hostLoadedRef = useRef(false)
  useEffect(() => {
    if (visible && !hostLoadedRef.current) {
      hostLoadedRef.current = true
      loadDefaultHost()
    }
  }, [visible])

  if (!visible) return null

  // A failed connect or create: the backend recorded it (GetOpenFailure), so
  // its plain-language message is the main line and the raw error goes
  // beneath it. If no failure is recorded or the call fails, the raw error is
  // shown alone, as before.
  const showFailure = async (err) => {
    const raw = String(err)
    let failure = null
    try {
      failure = await GetOpenFailure()
    } catch { /* fall back to the raw error */ }
    if (failure?.message) {
      showError(failure.message, raw)
    } else {
      showError(raw)
    }
  }

  const handleConnect = async () => {
    if (!dbName || !user) {
      showError('Database name and username are required')
      return
    }
    setBusy('connect')
    showError('')
    try {
      // null when the attempt was cancelled (handleCancelAttempt).
      const info = await ConnectPostgres(host, port, dbName, user, password, sslMode)
      if (info) {
        // A successful connect closes the dialog; the password is not kept.
        setPassword(INITIAL_FIELDS.password)
        onConnect(info)
      }
    } catch (err) {
      await showFailure(err)
      // The error shows inline here; the parent shows only the status bar
      // message (no modal), since the settings can be fixed in this dialog.
      if (onFailure) onFailure(err)
    } finally {
      setBusy(null)
    }
  }

  // belongsToSomethingElse checks the named database before Create & Connect
  // or Push adds tables to it. It returns true when the action should stop
  // here: the database has tables and no timeline, so the question is shown,
  // or the check was cancelled (null). A failed check returns false: the
  // action reports the connection error itself, and the backend makes the
  // same check and refuses on its own.
  const belongsToSomethingElse = async (action) => {
    let target
    try {
      target = await CheckPostgresTarget(host, port, dbName, user, password, sslMode)
    } catch {
      return false
    }
    if (!target) return true
    if (!target.hasTimeline && target.otherTableCount > 0) {
      setOtherTables({ action, count: target.otherTableCount, names: target.otherTables || [] })
      return true
    }
    return false
  }

  const handleCreate = async (addToOtherTables = false) => {
    if (!dbName || !user) {
      showError('Database name and username are required')
      return
    }
    setBusy('create')
    showError('')
    try {
      if (!addToOtherTables && await belongsToSomethingElse('create')) return
      const info = await CreatePostgresDatabase(host, port, dbName, user, password, sslMode, addToOtherTables)
      if (info) {
        // A successful connect closes the dialog; the password is not kept.
        setPassword(INITIAL_FIELDS.password)
        onConnect(info)
      }
    } catch (err) {
      await showFailure(err)
      // The error shows inline here; the parent shows only the status bar
      // message (no modal), since the settings can be fixed in this dialog.
      if (onFailure) onFailure(err)
    } finally {
      setBusy(null)
    }
  }

  const handlePush = async (addToOtherTables = false) => {
    if (!dbName || !user) {
      showError('Database name and username are required')
      return
    }
    if (!addToOtherTables) {
      setBusy('check')
      showError('')
      try {
        if (await belongsToSomethingElse('push')) return
      } finally {
        setBusy(null)
      }
    }
    // Delegate to parent; dialog closes and ImportProgress shows status
    onPush(host, port, dbName, user, password, sslMode, addToOtherTables)
  }

  // The examiner's answer to the other-tables question.
  const handleAddAnyway = () => {
    const action = otherTables.action
    setOtherTables(null)
    if (action === 'push') {
      handlePush(true)
    } else {
      handleCreate(true)
    }
  }

  // Cancels the connect or create in progress. The backend returns null for
  // it: no switch, the current database stays open, and no failure dialog.
  const handleCancelAttempt = () => {
    CancelPostgresConnect().catch(() => {})
    showError('Connection attempt cancelled.')
  }

  // Closing the dialog (x, overlay, or Cancel when idle) cancels any attempt.
  // In connect mode it also clears the password; the other fields are kept.
  const handleClose = () => {
    if (loading) CancelPostgresConnect().catch(() => {})
    setOtherTables(null)
    if (mode !== 'push') setPassword(INITIAL_FIELDS.password)
    onClose()
  }

  // Reset restores every field to its first-open value, host included (from
  // the Settings default, as on open), and clears the inline error.
  const handleReset = () => {
    setHost(INITIAL_FIELDS.host)
    setPort(INITIAL_FIELDS.port)
    setDbName(INITIAL_FIELDS.dbName)
    setUser(INITIAL_FIELDS.user)
    setPassword(INITIAL_FIELDS.password)
    setSslMode(INITIAL_FIELDS.sslMode)
    showError('')
    loadDefaultHost()
  }

  const handleKeyDown = (e) => {
    if (e.key === 'Enter' && !locked) {
      if (mode === 'push') {
        handlePush()
      } else {
        handleConnect()
      }
    }
  }

  return (
    <div className="modal-overlay" onClick={handleClose}>
      <div className="pg-dialog" onClick={(e) => e.stopPropagation()}>
        <div className="pg-header">
          <h2>{mode === 'push' ? 'Push to PostgreSQL' : 'Connect to PostgreSQL'}</h2>
          <button className="modal-close" onClick={handleClose}>x</button>
        </div>
        <div className="pg-content">
          <div className="pg-field">
            <label>Host</label>
            <input
              type="text"
              value={host}
              onChange={(e) => setHost(e.target.value)}
              onKeyDown={handleKeyDown}
              placeholder="localhost"
              disabled={locked}
            />
          </div>
          <div className="pg-field">
            <label>Port</label>
            <input
              type="text"
              value={port}
              onChange={(e) => setPort(e.target.value)}
              onKeyDown={handleKeyDown}
              placeholder="5432"
              disabled={locked}
            />
          </div>
          <div className="pg-field">
            <label>Database Name</label>
            <input
              type="text"
              value={dbName}
              onChange={(e) => setDbName(e.target.value)}
              onKeyDown={handleKeyDown}
              placeholder="4n6time"
              disabled={locked}
              autoFocus
            />
          </div>
          <div className="pg-field">
            <label>Username</label>
            <input
              type="text"
              value={user}
              onChange={(e) => setUser(e.target.value)}
              onKeyDown={handleKeyDown}
              placeholder="postgres"
              disabled={locked}
            />
          </div>
          <div className="pg-field">
            <label>Password</label>
            <input
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              onKeyDown={handleKeyDown}
              disabled={locked}
            />
          </div>
          <div className="pg-field">
            <label>SSL Mode</label>
            <select
              value={sslMode}
              onChange={(e) => setSslMode(e.target.value)}
              disabled={locked}
            >
              <option value="disable">disable (no encryption)</option>
              <option value="prefer">prefer (encrypt if the server can)</option>
              <option value="require">require (always encrypt)</option>
              <option value="verify-ca">verify-ca (encrypt, check the certificate authority)</option>
              <option value="verify-full">verify-full (encrypt, check the certificate and host name)</option>
            </select>
          </div>
          {sslWarning && <div className="pg-warning">{sslWarning}</div>}
          {mode !== 'push' && (
            <div className="pg-reset-row">
              <button type="button" className="pg-reset" onClick={handleReset} disabled={locked}>
                Reset
              </button>
            </div>
          )}
          {error && (
            <div className="pg-error">
              {error}
              {errorDetail && <div className="pg-error-detail">{errorDetail}</div>}
            </div>
          )}
          {otherTables && (
            <div className="pg-warning">
              <strong>"{dbName}" is not a 4n6time database.</strong> It already
              has {otherTables.count.toLocaleString()} {otherTables.count === 1 ? 'table' : 'tables'} from
              something else ({otherTables.names.join(', ')}{otherTables.count > otherTables.names.length ? ', ...' : ''}).
              {otherTables.action === 'push'
                ? ' Pushing here adds the 4n6time tables beside them.'
                : ' Creating here adds the 4n6time tables beside them.'}
              {' '}Nothing has been changed yet.
            </div>
          )}
          {otherTables ? (
            <div className="pg-actions">
              <button onClick={handleAddAnyway}>Add the tables anyway</button>
              <button className="pg-cancel" onClick={() => setOtherTables(null)}>
                Go back
              </button>
            </div>
          ) : (
            <div className="pg-actions">
              {mode === 'push' ? (
                <button onClick={() => handlePush()} disabled={loading}>
                  {busy === 'check' ? 'Checking...' : 'Push Data'}
                </button>
              ) : (
                <>
                  <button onClick={handleConnect} disabled={loading}>
                    {busy === 'connect' ? 'Connecting...' : 'Connect'}
                  </button>
                  <button onClick={() => handleCreate()} disabled={loading}>
                    {busy === 'create' ? 'Creating...' : 'Create & Connect'}
                  </button>
                </>
              )}
              {/* During an attempt Cancel stops it and keeps the dialog open
                  so the settings can be corrected; otherwise it closes. */}
              <button className="pg-cancel" onClick={loading ? handleCancelAttempt : handleClose}>
                Cancel
              </button>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}

export default PostgresDialog
