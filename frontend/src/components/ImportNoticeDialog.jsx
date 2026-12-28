// ImportNoticeDialog tells the examiner that a single-file import had
// timestamp values that were not a time, or shows a warning about the imported
// events. The notice holds the file's base name, the number of events
// imported, the number of unparseable timestamp values, and the warning text.
// The parent sets it only when that count is greater than zero or there is a
// warning.
export default function ImportNoticeDialog({ notice, onClose }) {
  if (!notice) return null

  const imported = (notice.imported || 0).toLocaleString()
  const skipped = (notice.unparseable || 0).toLocaleString()
  // With logging off, the examples were never written, so say how to get them.
  const hint = notice.logEnabled
    ? 'See log for details.'
    : 'Enable Help > Logging and re-import to record which values they were.'
  const message = notice.unparseable > 0
    ? `Imported ${imported} events from ${notice.file}. ${skipped} timestamp value(s) were not a time.`
    : `Imported ${imported} events from ${notice.file}.`
  // A row that is one event is kept and shown as "Not a time", with the text
  // in its extra field. A format that makes one event per timestamp column
  // (EZ Tools, mac_apt) makes no event for that value.
  const detail = notice.unparseable > 0
    ? `Rows with one timestamp are kept and shown as "Not a time", with the original text in the extra field. Formats that make an event per timestamp column make no event for that value. File > Imports... keeps the count. ${hint}`
    : ''

  return (
    <div className="modal-overlay" onClick={onClose}>
      <div className="recursive-summary-dialog" onClick={e => e.stopPropagation()}>
        <div className="recursive-summary-header">
          <h2>Import Complete</h2>
          <button className="modal-close" onClick={onClose}>x</button>
        </div>
        <div className="recursive-summary-content">
          <p>{message}</p>
          {detail && <p>{detail}</p>}
          {notice.warning && <p>{notice.warning}</p>}
        </div>
        <div className="recursive-summary-header">
          <span />
          <button onClick={onClose}>OK</button>
        </div>
      </div>
    </div>
  )
}
