import { useState } from 'react'

const helpSections = [
  {
    id: 'getting-started',
    title: 'Getting Started',
    content: `4n6time is a forensic timeline analysis tool that helps investigators view, filter, and analyze digital forensic timelines.

To begin, you can either open an existing database, import a timeline file, or connect to a PostgreSQL server. Once data is loaded, right-click any event row to open related events in a new tab for side-by-side investigation.

Open Database: Opens a previously created SQLite database file (.db). Use File > Open Database or the Open button in the toolbar.

Import Timeline: Choose a timeline file, enter an optional label (for example, the hostname the data came from), and the file is imported. If no database is open, you are first asked to choose or create a SQLite database file. Use File > Import Timeline or the Import button in the toolbar. If you are already connected to a PostgreSQL database, importing writes directly to the server without prompting for a local file.

PostgreSQL: Connects to a PostgreSQL server. Click the PostgreSQL button on the welcome screen. See the PostgreSQL Support section for details.

Import Folder (Recursive): Walks the selected folder up to 3 levels deep and imports every supported EZ Tools CSV, macOS Unified Log, and mac_apt file. Use File > Import Folder (Recursive) or the Import Folder (Recursive) button on the welcome screen. See the Recursive Folder Import section for details.

Supported import formats:
- CSV: Standard log2timeline/Plaso CSV output (comma-delimited with standard forensic timeline columns)
- JSONL: Plaso JSON Lines output (both psort json_line format and raw Plaso storage format are supported)
- TLN: 5-field pipe-delimited timeline format
- L2TTLN: 7-field pipe-delimited extended timeline format
- Dynamic CSV: Plaso default output with variable columns defined by header row
- EZ Tools CSV: Output from Eric Zimmerman's tools (EvtxECmd, PECmd, LECmd, JLECmd, SBECmd, MFTECmd, AmcacheParser, SrumECmd, SumECmd, RBCmd, WxTCmd, AppCompatCacheParser, RecentFileCacheParser; 39 subtypes). Auto-detected when importing single files; use Import Folder (Recursive) for batch import.
- macOS Unified Log: CSV and JSONL output from Mandiant's unifiedlog_iterator. Auto-detected when importing single files and picked up by Import Folder (Recursive). See the macOS Unified Log Import section.
- mac_apt: CSV and JSONL output from ydkhatri's mac_apt. Auto-detected when importing single files and picked up by Import Folder (Recursive). See the mac_apt Import section.

After import, events are stored in the database (SQLite or PostgreSQL) for fast querying and can be reopened at any time without reimporting.`
  },
  {
    id: 'filtering',
    title: 'Filtering Events',
    content: `The filter panel lets you narrow down events based on field values and date ranges. Click the Filters button in the toolbar to open it.

Adding Filters:
Click "Add Filter" to create a new filter row. Each filter has three parts: a field name (e.g., source, sourcetype, desc), an operator (equals, not equals, contains, not contains), and a value. For equals/not equals, a dropdown shows all distinct values in that field. For contains/not contains, type any text.

Import: The field list includes Import, which filters to one imported file or label. Its dropdown lists each import that has events in the current tab, shown as the label and file name. Only equals is available. Events from before v0.16.0 have no import and are not listed.

Filter Logic:
Use the AND/OR toggle to control how multiple filters combine. AND means all filters must match. OR means any filter can match. The toggle only combines the filter rows: the date range, the keyword search, and the bookmark-only toggle always narrow the results, even under OR.

Examiner notes are filtered by the same rules. See the Examiner Notes section.

Date Range:
Set both a start and an end date to limit results to a specific time window; the range is applied only when both are set. A date without a time covers the whole day, so an end date of 2025-06-30 includes everything up to 2025-06-30 23:59:59. The date range is always ANDed with your filters, whichever logic you choose. All dates are UTC.

Applying and Clearing:
Click Apply to run the filters. Click Clear to remove all filters and show all events. The status bar shows how many filters are active.`
  },
  {
    id: 'searching',
    title: 'Searching',
    content: `The search bar in the toolbar performs a text search across multiple event fields simultaneously.

Type your search term and press Enter or click the Search button. The search looks for partial matches in these fields: description, filename, source, source type, type, user, host, extra, tag, URL, source name, computer name, format, and notes. The match ignores case on both SQLite and PostgreSQL, so powershell finds PowerShell. The text is matched as typed: % and _ are ordinary characters, so 100% finds only text that contains "100%". The "contains" and "does not contain" filters in the filter panel work the same way, and they also work on number columns such as offset.

Letters outside the English alphabet: case is ignored for these too (müller finds MÜLLER). On PostgreSQL this depends on the database's locale; a database created with the C locale ignores case for A to Z only.

Matching text is highlighted in the grid and detail panel. Highlight colors adapt to the active theme for optimal readability.

Search works alongside filters. If you have active filters and perform a search, both conditions must be satisfied (AND logic), even when the filter logic is OR. The status bar shows the active search term.

Examiner notes: The search applies to examiner notes too. A note matches through its description, tag, source (EXAMINER), or source type (Examiner Note). On SQLite, searching "examiner" or "note" therefore matches every note.

To clear the search, click the "x" button next to the search input.`
  },
  {
    id: 'advanced-search',
    title: 'Advanced Search',
    content: `Advanced search mode lets you write SQL WHERE clauses directly for precise queries. Toggle between simple keyword search and SQL mode using the Aa/SQL button next to the search bar.

Toggling modes: Click the Aa/SQL button to switch. In simple mode (Aa), the search bar performs keyword matching across multiple fields. In SQL mode (SQL), the search bar accepts a raw WHERE clause.

SQL syntax: Write any valid SQL WHERE clause using the field names from the database. Examples:

source = 'FILE'
desc LIKE '%malware%' AND host = 'WORKSTATION1'
datetime BETWEEN '2025-01-01' AND '2025-06-01'
source = 'WEBHIST' OR source = 'OLECF'
tag LIKE '%important%'

Dates in a clause: Datetimes are compared exactly as typed, in UTC. A date with no time means midnight at the start of that day, so datetime <= '2025-06-30' stops at 2025-06-30 00:00:00 and leaves out the rest of the 30th. Write datetime <= '2025-06-30 23:59:59' or datetime < '2025-07-01' to include the whole day. The simple-mode date range, by contrast, includes the whole end day.

Examiner notes: Every condition in the clause applies to examiner notes as well, exactly as it does to timeline events. Each note acts as a row with source EXAMINER, source type Examiner Note, its description as desc, its own datetime, tag, color, and bookmark, and every other field empty. A condition on an empty field is not true for a note, so host = 'WS1' leaves notes out, while host = 'WS1' OR color = 'RED' includes red notes. Use source = 'EXAMINER' or sourcetype = 'Examiner Note' to select only notes. Comparisons with = are case-sensitive, so source = 'examiner' matches no note.

LIKE in a clause is the database's own: % matches any run of characters and _ matches one. On SQLite it ignores case for A to Z. On PostgreSQL it is case-sensitive; write ILIKE there to ignore case. Simple mode hides this difference, advanced mode runs what you type.

Field reference: Click the ? button next to the search bar to see all 30 available field names and supported operators (=, !=, LIKE, NOT LIKE, >, <, >=, <=, AND, OR, BETWEEN, IN).

PostgreSQL note: When connected to a PostgreSQL database, the columns desc, user, and offset are SQL reserved words. These are automatically double-quoted before execution, so you can use them as-is in your queries.

Not permitted: Semicolons and SQL comments (-- and /*) are rejected with an error before the query runs, on both SQLite and PostgreSQL. A WHERE clause never needs them. They are allowed inside quoted string values, so desc LIKE '%a;b%' works. A quote that is never closed and parentheses that do not match are rejected too.

Read-only: An advanced search can only read. It runs on a read-only connection (SQLite) or in a read-only transaction (PostgreSQL), so no clause can change, add, or delete data, including one loaded from a saved query in a database someone else gave you.

Time limit: An advanced search that has not answered after 5 minutes is stopped with an error. An advanced export is given 1 hour. On PostgreSQL a clause can still call server functions that the login role is allowed to call, so connect with an ordinary role, not a superuser.

Saving advanced queries: Click the Save button (floppy disk icon) to save the current SQL query with a name. Saved advanced queries appear in the Saved Queries panel with a "SQL:" prefix. Loading a saved advanced query automatically switches to SQL mode.

What applies in advanced mode: The WHERE clause is the whole query. Only the clause and the current tab's base query (for tabs opened with right-click) are applied, to the grid, the histogram, and Export CSV alike. The tab's base query matches the same rows in advanced mode as in simple mode. The filter panel, the date range, the bookmark-only toggle, and histogram click and drag-to-select do not apply in advanced mode, so they are disabled while it is active. Their settings are kept and apply again when you switch back to simple mode. To filter on these in advanced mode, add the condition to your clause, for example:

desc LIKE '%malware%' AND bookmark = 1
host = 'WS1' AND datetime BETWEEN '2025-01-01' AND '2025-01-31 23:59:59'`
  },
  {
    id: 'bookmarks',
    title: 'Bookmarks',
    content: `Bookmark events to flag them for later review. Bookmarks are stored in the database and persist between sessions.

Click the star icon in the leftmost grid column to toggle a bookmark on any event. You can also toggle bookmarks from the event detail panel using the star button next to "Event Detail."

To view only bookmarked events, click the star button in the toolbar (next to the search bar). The status bar shows when the bookmark filter is active. Click the star button again to show all events.

Bookmarks work alongside filters and search. When the bookmark filter is active, only bookmarked events matching your other criteria are shown.`
  },
  {
    id: 'timeline',
    title: 'Timeline Histogram',
    content: `The timeline histogram provides a visual overview of event distribution over time. Click the Timeline button in the toolbar to show or hide it.

The histogram automatically adjusts its time buckets based on the date range of your data: monthly buckets for multi-year spans, daily for within a single year, and hourly for a single day.

Clicking a bar in the histogram sets the date range filter to that time period and opens the filter panel. This lets you quickly drill into activity spikes. The histogram also respects active filters and search terms, so you can see the time distribution of your filtered results.

In advanced search (SQL) mode, the histogram shows the distribution for the WHERE clause (and the tab's base query) only, matching the grid. Click and drag-to-select are disabled there because the date range filter does not apply; add a datetime condition to the clause instead.

Dates the chart leaves out: events with no time, placeholder dates that tools write for an unset time (1601-01-01 00:00:00 and earlier, and exactly 1970-01-01 00:00:00), and dates from 2100 on. One such value would stretch the chart across centuries. Real dates before 1970 are charted. The same rule sets the date range the filter panel offers. The events themselves are still in the grid.

Hovering over a bar shows the time period, the event count, and the number of examiner notes in that period.

Examiner notes lane: A strip below the bars shows a marker in each time slot that contains examiner notes. The marker shows where notes are, not how many; hover over it for the counts. Notes never add to the bar heights, which count timeline events only. Clicking a marker sets the date range to that slot, like clicking a bar (simple mode only).

Which notes are drawn: The histogram applies your filters and search to notes the same way the grid does. The chart's span then decides which matching notes appear in the lane:
- With a date range set, the chart covers that range and shows every matching note in it.
- With no date range, the chart covers the span of the matching events. Notes outside that span are listed in the grid but not drawn.
- When the filters match only notes and no events, the chart covers the span of those notes.`
  },
  {
    id: 'saved-queries',
    title: 'Saved Queries',
    content: `Saved queries let you store and recall filter combinations for repeated use. Click the Saved Queries button in the toolbar to open the panel.

To save a query: Set up your desired filters, then open the Saved Queries panel and type a name for the query. Click Save. The current filter configuration (including date range and logic) is stored.

To load a query: Click on a saved query name to apply its filters immediately.

To delete a query: Click the delete button next to the query name.

Saved queries are stored per-database, so each database has its own set of saved queries.

Tab queries: When a tab has a base query (opened via right-click), a save icon appears on the tab. Clicking it lets you name and save that tab's filter as a saved query. When you later load a saved tab query from the Saved Queries panel, it opens in a new tab rather than replacing the current view.`
  },
  {
    id: 'tabs',
    title: 'Tab System',
    content: `The tab system lets you open multiple filtered views of your data simultaneously, each with independent filters, search, and pagination.

Opening a new tab: Right-click any row in the event grid to open the context menu. Select a field value from the "Search in new tab" options. A new tab opens filtered to events matching that value. Available fields include filename, host, user, source, sourcetype, description, URL, computer name, event identifier, and source name. For an event that belongs to an import, the menu also has an Import entry that opens a tab showing that import's events. The original tab is unchanged.

Tab behavior: Each tab maintains its own filter state, search term, pagination position, and date range. Switching tabs restores the exact state you left. The filter panel's dropdown values are scoped to that tab's base query, so you see only values present in that tab's data.

Saving tab queries: When a tab has a base query, a save icon (floppy disk) appears on the tab bar. Click it to save the tab's filter as a named saved query. Loading that saved query later opens it in a new tab.

Stale data indicator: When you modify data in one tab (change a color, toggle a bookmark, edit a field), other tabs show a dot on their tab label indicating their data may be out of date. Click the Refresh button that appears on those tabs to reload their data.

Session persistence: When you close a database or the application, your open tabs are saved. The next time you open the same database, you are prompted to restore the saved tabs. Click Restore to reopen them or Dismiss to start fresh. If auto-restore is enabled in Settings, tabs restore automatically without the prompt.

Tab limit: The maximum number of tabs is configurable via Tools > Settings (default 5). If you reach the limit, close a tab before opening a new one, or increase the limit in Settings.

Close confirmation: When you close the application with a database open, a confirmation dialog appears. Clicking Close saves your tab session and exits. Clicking Cancel keeps the application open.`
  },
  {
    id: 'settings',
    title: 'Settings',
    content: `The Settings dialog (Tools > Settings) provides centralized configuration for application preferences.

Max open tabs: The maximum number of tabs that can be open at once. Default is 5. Range is 1 to 20. When the limit is reached, close an existing tab before opening a new one. Applies immediately on save.

Auto-restore tabs: When enabled, open tabs are automatically restored the next time you open the same database, without showing the restore prompt. When disabled (default), a notification bar appears offering to restore tabs. You can restore or dismiss it.

Default PostgreSQL hostname: Pre-fills the Host field in the PostgreSQL connection dialog the first time it opens after startup, and whenever you click Reset in that dialog. Later opens keep the host last typed there. Useful if you always connect to the same server. Leave blank to use "localhost" as the default.

To open Settings: Use the menu Tools > Settings.`
  },
  {
    id: 'columns',
    title: 'Column Chooser',
    content: `The column chooser lets you control which columns are visible in the event grid. Click the Columns button in the toolbar to open it.

Toggle columns on or off by clicking them. Some columns are hidden by default to reduce clutter (ID, Filename, Inode, Notes, Format, Extra, Color, URL, Record Number, Event ID, Event Type, Source Name, User SID, Computer). You can show any of these by toggling them in the column chooser.

Columns can also be resized by dragging the column header borders, and reordered by dragging column headers.`
  },
  {
    id: 'event-detail',
    title: 'Event Details',
    content: `Click any row in the event grid to see its full details in the detail panel below the grid.

The detail panel shows all fields for the selected event, including fields not visible in the grid. You can resize the detail panel by dragging the resize handle between the grid and the detail panel.

Notes and Report: Each event has Notes and Report Notes fields you can edit. You can also mark events as "In Report" and assign a color tag for visual highlighting. Click Save after making changes.

Color-tagged events appear with a colored left border and subtle background tint in the grid for easy identification.`
  },
  {
    id: 'examiner-notes',
    title: 'Examiner Notes',
    content: `Examiner notes let you add your own timestamped investigation notes directly into the timeline grid alongside evidence events.

Adding a note: Click the + button in the toolbar to open the Add Note dialog. Enter a date and time for the note and a description, then click Add Note to create it.

Date and time: The date and time are UTC. Type them as YYYY-MM-DD HH:MM:SS, for example 2009-07-14 04:58:36, or paste a timestamp copied from the grid, such as 2009-07-14T04:58:36Z. Time zone offsets (such as +05:00) are rejected rather than converted, and so are fractional seconds, a date without a time, and dates that do not exist (such as 2025-02-31). Notes are stored in the standard YYYY-MM-DD HH:MM:SS form whichever way you entered them.

How notes appear: Examiner notes appear in the main event grid with source "EXAMINER" and source type "Examiner Note". They are interleaved with evidence events by datetime, so they appear in chronological context. Notes use negative IDs internally to distinguish them from evidence events. In the timeline histogram, notes appear in their own lane below the bars (see Timeline Histogram).

Editing notes: Examiner notes are immutable after creation. You can change the color and toggle the bookmark, but you cannot edit the description, tag, or datetime. To correct a note, delete it and create a new one.

Deleting notes: Select an examiner note in the grid to open it in the detail panel. The detail panel shows a "Delete Note" button for examiner notes. Click it to permanently remove the note.

Color coding and bookmarks: You can assign a color to an examiner note using the color picker in the detail panel, and toggle its bookmark star. Colors and bookmarks work the same as for evidence events.

Filtering: Examiner notes filter exactly like timeline events, in simple and advanced mode, in the grid, the count, the export, and the histogram. Each note acts as a row with source EXAMINER, source type Examiner Note, its description as desc, its own datetime, tag, color, and bookmark, and every other field empty.
- To show only notes, filter on source = EXAMINER or source type = Examiner Note. To hide them, use source != EXAMINER.
- A condition on a field notes do not have (host, user, filename, import, and so on) is never true for a note, so under AND it hides notes. Under OR, a note still appears when another condition matches it: host = WS1 OR color = RED shows red notes.
- Source conditions treat EXAMINER like any other value. source = FILE hides notes, source contains exam shows them, and source = examiner (lowercase) does not match them, because = is case-sensitive.
- The value lists in a pivot tab's filter panel count the tab's notes as well as its events.
- Keyword search, the date range, bookmark-only, and a pivot tab's base query apply to notes as they do to events.

Dates: Note times are UTC and display as UTC in the grid and export, in the form 2025-01-10T10:00:00Z.`
  },
  {
    id: 'bulk-editing',
    title: 'Bulk Editing',
    content: `Bulk editing lets you apply changes to multiple events at once.

Selecting multiple rows: Hold Shift and click to select a range of rows. Hold Ctrl (Cmd on macOS) and click to toggle individual rows. Selected rows are highlighted in the grid.

Bulk action bar: When more than one row is selected, the detail panel is replaced by a bulk action bar. The bar shows the number of selected events and provides these controls:

Color swatches: Click a color swatch to stage that color for application. The selected swatch shows a blue outline. Click the "None" swatch (dashed border) to stage clearing the color.

Tag input: Type a tag name to stage it for application. Tags are appended to existing tags on each event, avoiding duplicates.

Apply Changes: Click this button to apply the staged color and/or tag to all selected events. The button is disabled until you select a color or enter a tag. Both can be applied in a single action. The changed rows update in place without reloading the page, which keeps bulk edits fast on large databases. The page reloads only when what you are viewing depends on the changed field, for example a filter, tab, keyword search, or advanced search on color or tag.

Bookmark All / Unbookmark All: Set or clear the bookmark flag on all selected events immediately (no need to click Apply Changes).

Clear Selection: Deselects all rows and returns to the normal detail panel view.

Examiner note protection: When bulk editing a mixed selection of evidence events and examiner notes, tag changes only apply to evidence events. Examiner note tags are immutable and are skipped during bulk tag operations. Color and bookmark changes apply to both.`
  },
  {
    id: 'multi-import',
    title: 'Multi-Import',
    content: `When a database is already open, importing a timeline file adds the new data to the existing database instead of creating a new one.

How it works: If you have a SQLite database open and click Import (or File > Import Timeline), the file chooser opens directly without prompting for a new database location. The imported events are added to the existing database alongside any events already there. The grid refreshes to show the combined data.

Use case: This is useful for building a single investigation database from multiple evidence sources. For example, you might import a filesystem timeline first, then import a browser history timeline, then a Windows event log timeline, all into the same database. Each import adds to the existing data.

PostgreSQL: The same behavior applies when connected to a PostgreSQL database. Importing always writes directly to the connected server.

Labels: When you pick a file or folder, you can enter a label such as the hostname the data came from. The label defaults to the file name without its extension, or to the folder name, and you can leave it empty. Each event records its import, so you can filter by Import or pivot to one import from the right-click menu. Labels and file names are recorded when the import runs and cannot be edited afterward.

Note: There is no undo for an import. If you import the wrong file, you would need to start with a fresh database. Consider keeping backups of your database file before importing additional sources.`
  },
  {
    id: 'import-provenance',
    title: 'Import Labels and Provenance',
    content: `Every import is recorded. Each file you import, through Import Timeline or Import Folder (Recursive), creates an import record with its file name, an optional label, its format, the time it was imported (UTC), its event count, and a status of complete or failed. Each event stores the import it came from.

Labels: After you choose a file or folder, the import dialog asks for an optional label, for example the host the data came from. The field is pre-filled with the file name without its extension, or with the folder name. Press Enter to import, or Escape to cancel. Cancelling either dialog imports nothing.

Recursive folder import: Each file imported from the folder gets its own record, labeled with the label you enter. Skipped files get no record, including unrecognized formats and duplicate Unified Log or mac_apt exports. A file that failed to parse gets a record with status failed.

Import section: The event detail panel has a read-only Import section with the label, file, format, and import time. Events from before v0.16.0 show "Imported before v0.16.0 (no import record)". Examiner notes have no Import section.

Filtering and pivoting: The filter panel's Import field filters to one import, and right-click an event to open an Import entry in the Search in new tab menu. The new tab's title shows the label, or the file name when there is no label.

Export: The CSV export has an import_file column that names the file each event came from. It is empty for events from before v0.16.0. The internal import number is not exported.

PostgreSQL: Push to PostgreSQL copies the import records, and each event stays attached to its import.

Import records are read-only in the application. The label and file name cannot be edited, and records cannot be deleted from the application. To see every record, use File > Imports... (see Imports List and Import Failures).`
  },
  {
    id: 'imports-list',
    title: 'Imports List and Import Failures',
    content: `Imports list: File > Imports... lists every import record in the open database: its ID, label, file name, status, event count, the time it was imported (UTC), the dates of its first and last event, what the timestamp check counted, and the error message for a failed import. Failed imports are highlighted. The list is read-only and is read fresh each time it opens. Events imported before v0.16.0 have no import record and are not listed.

Import failure dialog: When a single-file import fails, the Import Failed dialog shows the file, the error, and what the failure left in the database. In most failures that is "No events from this file were added". If the events were saved but a later step failed (for example updating the import record or the filter panel values), the dialog says so, and the grid reloads so those events appear. When the import has a record, Show Imports opens the Imports list with the failed record highlighted. The status bar also shows the error.

Recursive folder import: A file that fails is listed in the summary's skipped files, as "parse error" when it could not be read, or "insert error" when it was read but the database rejected its events. Its record is marked failed with the error text.

Logging: Every import failure is written to the log at ERROR level with the file name and import ID, when logging is enabled (Help > Logging).

Timestamps that are not a time: Every imported event passes one check before it is stored. Its date and time must be a real date and time in a form 4n6time knows; they are stored in UTC, and a UTC offset in the file is applied. Nothing is cut to length, given a made-up midnight, or stored as typed.

- An event with no time (the file had none, or a marker such as "Not a time" or 0000-00-00) is stored with no time. The grid and the detail panel show "Not a time". These events come after all dated events in the grid, on both SQLite and PostgreSQL.
- Text that is not a time (an impossible date such as February 30, a bare number, a US-style date in a file that does not say which order it uses) is counted. When the row is one event (L2T CSV, dynamic CSV, Plaso JSONL, TLN), the event is kept with no time and the original text is added to its extra field as "unparsed_datetime: ...". When the format makes one event per timestamp column (EZ Tools, mac_apt), that value makes no event and the row's other timestamps still do.
- The count is shown after the import, kept in File > Imports... under Timestamp check, and the log lists up to 10 examples per file.
- Events before 1970 or more than a day in the future are stored as read and counted, because a file full of them usually means a wrong epoch or unit.
- Bytes that are not valid text (invalid UTF-8, or a NUL) are replaced or removed, and counted.

Events with no time never match a date range, and they are not in the timeline histogram. To list them, use advanced search with: datetime IS NULL

Databases from before v0.21.0: events already stored keep what the older version wrote, which can include a wrong time (an EZ Tools timestamp written with a UTC offset other than +00:00 had the offset dropped) or text in the date column. Import the source files again into a new database to get the checked values. Imports made before v0.21.0 show a dash under Event dates.`
  },
  {
    id: 'export',
    title: 'Exporting Data',
    content: `Export your current view to a CSV file using File > Export CSV or the Export CSV button in the toolbar.

In simple mode, the export respects your current filters, search, date range, bookmark-only filter, and the tab's base query, and it includes examiner notes as the grid does. Only the events matching your current query are exported. This is useful for creating focused reports or sharing subsets of timeline data with other analysts.

In advanced search (SQL) mode, the export contains exactly the rows shown in the grid: the same WHERE clause, the same tab base query, and the same examiner notes.

Columns: The first 23 columns are the event fields in their long-standing order. Column 24 is import_file, which names the file the event came from (empty for events from before v0.16.0). Columns 25 to 31, added in v0.20.0, are URL, record_number, event_identifier, event_type, source_name, user_sid, and computer_name. No earlier column moved.

Formula-safe export: Spreadsheets treat a cell that starts with =, +, - or @ as a formula. Evidence text such as a file name, a command line, or a URL can start that way, and opening the export in Excel or LibreOffice would then run it. By default the export puts a single quote (') in front of such cells so they show as text. The message after the export says how many cells were changed. The number columns and the datetime format are not affected. If another tool reads the export and needs every cell exactly as stored, turn off "Formula-safe CSV export" in Tools > Settings.

Dates are exported as UTC, in the form 2025-01-10T10:00:00Z, the same as the grid shows them.

You will be prompted to choose a filename and location for the exported CSV file.`
  },
  {
    id: 'themes',
    title: 'Themes',
    content: `4n6time includes multiple color themes to suit different preferences and working conditions. Access themes through View > Theme or Ctrl+T.

Available themes: Forensic Dark (default), Classic Dark, High Contrast, Light, Solarized Dark, Monokai, Dracula, Nord, Gruvbox, Matrix, and Forensic Blue.

High Contrast is designed for maximum readability. Light theme is available for well-lit environments. Your theme selection is saved and persists across sessions.`
  },
  {
    id: 'postgresql',
    title: 'PostgreSQL Support',
    content: `4n6time can use a PostgreSQL server as an alternative to local SQLite databases. This is useful for team environments, larger datasets, or when you want centralized storage.

Connecting: Click the PostgreSQL button on the welcome screen to open the connection dialog. Enter the host, port (default 5432), database name, username, and password. SSL Mode: The list starts on prefer, which encrypts the connection when the server offers TLS and still connects when it does not. disable never encrypts. require always encrypts but does not check who the server is. verify-ca also checks that the server's certificate comes from a trusted authority, and verify-full checks the host name as well; both use the system's trusted certificates. For a server on another machine, use require or stricter. The dialog warns when the chosen mode can send the password and the evidence unencrypted.

Timeout: A connection attempt gives up after 10 seconds if the server does not answer, and the dialog says "Could not reach the PostgreSQL server (no response after 10 seconds)." A wrong port can look like a hang when a firewall silently drops the connection; check the host and port first. The PGCONNECT_TIMEOUT environment variable (in seconds) overrides the 10-second limit.

Cancel: While Connect or Create & Connect is running, only the button you clicked shows "Connecting..." or "Creating...". Click Cancel to stop the attempt. The dialog stays open with "Connection attempt cancelled." so you can correct the settings, and any database that was already open stays open. Closing the dialog also cancels an attempt.

Errors: When a connection fails, the dialog shows a plain explanation (for example that the server could not be reached, or that the username or password was rejected) with the raw error beneath it. The status bar shows the error too.

Reset: The Reset link under SSL Mode restores every field to its starting value, with the host from Settings, and clears the error. It is unavailable while an attempt is running. The password is cleared whenever the dialog closes; the other fields are kept for the next time you open it.

Connect vs Create & Connect: Use "Connect" when the database already has the 4n6time schema (the log2timeline table and associated metadata tables). Use "Create & Connect" when connecting to an empty database for the first time. This creates all the required tables and indexes, then connects. Connect never adds tables to a database that is not a 4n6time database; it says the database has no 4n6time schema and leaves it unchanged. Create & Connect and Push to PostgreSQL check the database you name first: if it already has tables and none of them is a 4n6time timeline, the dialog lists a few of them and asks before adding anything. "Go back" leaves that database untouched. An empty database, or one that is already a 4n6time database, is not asked about.

Busy database: While an import, an export, a push or a column upgrade is running, the open database cannot be closed or replaced. Close, Open and Connect say the database is busy; try again when the operation has finished. A grid or chart query that is still running is stopped instead.

Importing into PostgreSQL: When you are connected to a PostgreSQL database, clicking Import (or File > Import Timeline) imports the timeline file directly into the server. The save dialog for choosing a local database file is skipped since events go straight to PostgreSQL.

Push to PostgreSQL: If you have a SQLite database open and want to copy its data to a PostgreSQL server, click the "Push to PostgreSQL" button in the toolbar. This opens the same connection dialog. After connecting, all events from the SQLite database are copied to the PostgreSQL server. Progress is reported in a dialog. The SQLite database remains open afterward so you can continue working locally.

Switching back: To return to working with local SQLite databases, close the current database (File > Close Database or Ctrl+W) and open or import as usual.`
  },
  {
    id: 'open-problems',
    title: 'When a Database Will Not Open',
    content: `If a database cannot be opened, any database you already had open stays open, with its tabs and filters as they were. After a successful open, the tab bar starts again from All Events and the new database's saved tabs are offered.

Database Is Read-Only: A database created by an older version of 4n6time needs a one-time upgrade the first time this version opens it. If the file is on read-only storage (a write-protected drive, or a read-only file or folder), the upgrade cannot be written, and this dialog explains that. Copy the database file to a writable location and open the copy. The original file is not changed. A database that is already up to date opens normally from read-only storage.

Database Not Opened: For any other failure, this dialog shows the file, a plain explanation, the raw error, and which database (if any) is still open. Common explanations: "This file isn't a 4n6time database." for a file that is not a 4n6time database at all (the file is not changed), and "The database file could not be opened." with a note to check that it exists and that you can read it. The status bar also shows the error.

PostgreSQL connection failures are shown inside the connection dialog instead, so you can correct the settings there. See PostgreSQL Support.`
  },
  {
    id: 'pagination',
    title: 'Pagination',
    content: `Events are displayed 1,000 per page with pagination controls in the toolbar.

Navigation buttons: First goes to page 1. Prev goes back one page. Next advances one page. Last goes to the final page. Buttons are disabled when you are already at the corresponding boundary.

Page input: The page number between Prev and Next is an editable field. Type a page number and press Enter to jump directly to that page. The value is validated to be between 1 and the total page count. If you type an invalid value and leave the field, it reverts to the current page number.

The total event count matching your current filters and search is displayed to the right of the pagination controls.`
  },
  {
    id: 'recount',
    title: 'Event Count and Recount Events',
    content: `The total number of events in a database is stored in the database and kept up to date by every import and push, so opening a large database or showing all events does not have to count every row. Totals for filtered views, searches, and examiner notes are always counted live.

Recount Events: Tools > Recount Events counts every event in the database and stores the result as the new total. A dialog shows the total (examiner notes are not included), and the header and the grid's total update to match. The old and new values are written to the log.

When to use it: Only if a total ever looks wrong, for example if the number of events shown with no filters does not match what you expect after imports from more than one computer into the same PostgreSQL database at the same moment. Recounting a very large PostgreSQL database can take a while.`
  },
  {
    id: 'logging',
    title: 'Logging',
    content: `4n6time includes a logging system for troubleshooting. Access it from Help > Logging.

Enabling logging: Click "Enable Logging" in the Logging dialog. You will be prompted to choose a location and filename for the log file. Once enabled, the dialog shows the log file path and a green "Enabled" badge.

What gets logged: Application startup and shutdown, database open and close events, import operations (start, duration, event count), push to PostgreSQL operations, query errors, export CSV operations, PostgreSQL connection events, and logging enable/disable events. Each entry includes a timestamp and level (INFO, WARN, or ERROR). Import failures are logged at ERROR with the file name and import ID, and a database not opened because it is on read-only storage is logged at WARN.

Disabling logging: Click "Disable Logging" to stop writing to the log file. The file is closed and can be reviewed with any text editor.

Persistence: Check "Resume logging on next launch" to have logging automatically restart when you open 4n6time. The log file is reopened in append mode so previous entries are preserved. Uncheck the option to stop automatic logging on future launches. This setting is stored in your system config directory.`
  },
  {
    id: 'eztool-import',
    title: 'EZ Tools Import',
    content: `EZ Tools are Eric Zimmerman's forensic artifact parsers for Windows evidence. 4n6time can import their CSV output directly, auto-detecting the tool and expanding multiple timestamp columns into individual timeline events.

Supported tools (produce timeline events):
- EvtxECmd: Windows Event Logs
- PECmd: Prefetch files, and the Timeline file written beside the output
- LECmd: LNK shortcut files
- JLECmd: Jump Lists (Automatic and Custom destinations)
- SBECmd: ShellBags
- MFTECmd: $MFT (NTFS file table), $J (USN journal) and $I30 (directory index entries, slack included)
- AmcacheParser: AssociatedFileEntries, UnassociatedFileEntries, ProgramEntries, DeviceContainers, DevicePnps, DriveBinaries, DriverPackages, ShortCuts
- SrumECmd: AppResourceUseInfo, AppTimeline, EnergyUsage, NetworkConnections, NetworkUsages, PushNotifications, vfuprov
- RBCmd: Recycle Bin ($I/$R records)
- WxTCmd: Activity output (Windows 10 Timeline)
- AppCompatCacheParser: ShimCache
- SumECmd: Clients, ClientsDetailed, DnsInfo, RoleAccesses, SystemIdentInfo (User Access Logging on Windows Server)
- RecentFileCacheParser: RecentFileCache.bcf (Windows 7). The cache stores no time per program, so each program is one event at the time the cache file was last written. That is the latest it can have been added, not when it ran.

Recognized but skipped (no timeline events):
- MFTECmd $Boot and $SDS: volume metadata and security descriptor data; contain no timestamp columns and are explicitly skipped rather than flagged as unknown formats.
- WxTCmd PackageIDs: reference/lookup table with no forensic timestamp data; explicitly skipped.
- SumECmd RoleInfos and ChainedDbInfo: lookup tables with no timestamps.

Skipped as repeats in a folder import: a PECmd Timeline file when its PECmd output is beside it, and SumECmd ClientsDetailed when Clients is beside it. Each repeats times the other file already holds. Either one imports when it is alone or picked by itself.

These skipped files appear in the recursive import summary dialog with the reason "no timestamp columns" so you know they were recognized and intentionally skipped, not failed.

28 subtypes total.

Single file import: Use the normal Import Timeline button (or File > Import Timeline). EZ Tool CSVs are auto-detected from their column headers. No special steps are needed.

Recursive folder import: Use the Import Folder (Recursive) button on the welcome screen (or File > Import Folder (Recursive)) to batch import supported EZ Tool CSV files from a folder tree. See the Recursive Folder Import section for details.

Multi-timestamp expansion: Each row in an EZ Tool CSV may contain multiple timestamp columns (e.g., Created, Modified, Accessed). Each non-empty timestamp becomes a separate timeline event. This gives you a complete picture of all temporal activity associated with each artifact.

Source identification: The source column identifies which tool produced the data. All source values are stored in uppercase. Values include EVTX (event logs), PF (prefetch), LNK (shortcuts), JUMPLIST (jump lists), AMCACHE (amcache), SRUM (system resource usage), FILESYSTEM (MFT, journal, recycle bin), SHELLBAGS (shell bags), WINDOWSTIMELINE (WxTCmd activity), REGISTRY (ShimCache), SUM (User Access Logging), and RECENTFILECACHE.

Type column: The type column shows which timestamp field each event represents. Examples: TimeCreated, LastRun, Created0x10, TargetModified, FirstInteracted, StartTime, DeletedOn. This tells you exactly what activity the timestamp records.

Database compatibility: EZ Tool imports work with both SQLite and PostgreSQL databases. You can import EZ Tool data into an existing database to combine it with other evidence sources like Plaso timelines, creating a unified investigation timeline.`
  },
  {
    id: 'recursive-import',
    title: 'Recursive Folder Import',
    content: `Import Folder (Recursive) imports every supported file in a folder tree at once, such as a KAPE collection or a folder of tool output. Use File > Import Folder (Recursive) or the Import Folder (Recursive) button on the welcome screen.

What it imports: EZ Tools CSV files, macOS Unified Log CSV and JSONL files, and mac_apt CSV and JSONL files. Other formats (L2T CSV, Plaso JSONL, TLN, dynamic CSV) are imported one file at a time with Import Timeline.

Depth: The import walks up to 3 levels below the selected folder (the selected folder is depth 0). Symlinks are not followed.

Summary: When the import finishes, a summary dialog shows the total events imported and a per-tool breakdown grouped by tool family (EZ Tools, UnifiedLog, mac_apt), with a subtotal for each family. Tools without a family appear under Other.

Unparseable timestamps: Every format counts timestamp values that are not a time (see Imports List and Import Failures). The summary shows the count in parentheses after the event count for each tool and each family. A collapsible section between the per-tool breakdown and the skipped files lists each file that had such values, with its count. The examples go to the log. If logging was off, the section says to enable Help > Logging and import again.

Skipped files: Expand the skipped files list to see every file that was not imported and the reason: unrecognized format, empty file, parse error, recognized but no timestamp columns (MFTECmd $Boot and $SDS, WxTCmd PackageIDs, SumECmd RoleInfos and ChainedDbInfo, and the mac_apt outputs Network_Details, Network_Interfaces, and FileSharing), or duplicate.

Duplicate Unified Log exports: A collection often holds both the CSV and JSONL output of the same unifiedlog_iterator run. Importing both would double every event, so duplicates are imported once. A CSV and a JSONL with the same base name in one directory are duplicates, as are files whose first record has the same boot UUID, timestamp (to the millisecond), and process UUID. The JSONL file is kept because it carries everything the CSV does plus message flags and evidence. Skipped copies are listed as "duplicate of <file> (same UnifiedLog data)". Files that only share a boot UUID are not duplicates, since separate collections from the same boot share it.

Duplicate mac_apt exports: A CSV and a JSONL of the same mac_apt output, with the same base name in one folder, import once. The JSONL file is kept, and the CSV is listed as "duplicate of <file> (same mac_apt data)". Untimed mac_apt outputs (Network_Details, Network_Interfaces, and FileSharing) have no timeline data, so each copy is listed in the skipped files with the reason "no timestamp columns".`
  },
  {
    id: 'unifiedlog-import',
    title: 'macOS Unified Log Import',
    content: `4n6time imports the output of unifiedlog_iterator from Mandiant's macos-UnifiedLogs project (tested with v0.7.0). It parses a macOS .logarchive (or a live system's logs) into CSV or JSONL. Both formats are auto-detected on single-file import and picked up by Import Folder (Recursive).

JSONL or CSV: Prefer JSONL. It contains everything in the CSV plus message flags and the evidence path. The CSV handles messages that span multiple lines, and output from older versions without the Parent Activity ID column also imports.

Field mapping: Every event has source UNIFIEDLOG and source type "macOS Unified Log". Type holds the Event Type (Log, Activity, Signpost, Simpledump, Statedump, Loss) and Event Type holds the Log Type (Default, Info, Debug, Error, Fault, and so on). Description holds the Message, or the Raw Message when Message is empty. Filename holds the Process, Source Name holds the Subsystem (blank when the record has none), and User holds the EUID.

Extra column: The extra column starts with the full-precision source timestamp, followed by category, pid, thread_id, library, library_uuid, activity IDs, process_uuid, boot_uuid, timezone, and raw_message. JSONL imports also include message_flags and evidence. The evidence path is trimmed to the part inside the .logarchive bundle (for example Persist/0000000000000078.tracev3), since the rest of the path describes the analysis machine.

Timestamps: The datetime column is second precision, the same as every other format. Use the timestamp entry in the extra column when you need sub-second ordering.

Skipped records: Records with no usable timestamp are skipped during import.`
  },
  {
    id: 'macapt-import',
    title: 'mac_apt Import',
    content: `4n6time imports the CSV and JSONL output of ydkhatri's mac_apt (tested with v1.36.2). Choose CSV or JSONL output when you run mac_apt. The SQLite (.db), TSV, and XLSX outputs are not supported.

Supported outputs: Safari, cookies, CFURL cache, quarantine records, install history, XProtect behavior, Utmpx and terminal sessions, sudo last run, TCC privacy permissions, users, internet accounts, Dock items, recent items, Spotlight shortcuts, DHCP leases, FsEvents, Biome, and the ASL system log. Spotlight store files and SpotlightConfig are supported too. Each timestamp column in a row becomes its own timeline event.

Single file: Use Import Timeline. The output is detected from its column headers (CSV) or its keys (JSONL).

Folder: Import Folder (Recursive) imports every mac_apt file in the tree. A CSV and JSONL pair of the same output in one folder imports once, keeping the JSONL. Outputs with no timestamps (Network_Details, Network_Interfaces, and FileSharing) are listed as skipped with the reason "no timestamp columns".

Spotlight store files: These are named Spotlight-<store>.csv and import from CSV only. Their timestamp columns vary by store, so each file's own columns decide which values become events. Expiration dates and ranking scores are never used as event times.

FsEvents times are approximate: The FsEvents output records when the fseventsd log file was last modified, not when each file system event happened. The event type says so.

Unparseable timestamps: A timestamp value that cannot be read produces no event, but the rest of its row still imports. After a single-file import, a notice reports how many values were not a time. If logging was on during the import, the notice says to see the log. Otherwise it says to turn on logging and import again. The log lists up to 10 examples per file, each with its row number, column name, and value. CSV rows count the header as row 1, so they match spreadsheet rows. JSONL examples give line numbers. In a folder import, the summary shows the skipped count after each tool and each family, and a collapsible table lists each file that had skipped values.`
  },
  {
    id: 'data-formats',
    title: 'Data Formats',
    content: `4n6time supports the following import formats:

CSV (log2timeline): The standard CSV format produced by Plaso's psort tool with the l2tcsv output module. Has 17 fixed columns including date, time, timezone, MACB, source, sourcetype, type, user, host, short description, filename, and more. Times are stored as written. If any event is not in UTC, a notice after the import says so. Run psort with UTC output to avoid mixing time zones.

JSONL (Plaso JSON Lines): Two sub-formats are supported. The psort json_line format contains fields like timestamp, datetime, source_short, source_long, and message. The raw Plaso storage format contains data_type (e.g., fs:stat, windows:evtx:record) and nested date_time objects. The parser auto-detects the format and maps data_type values to the appropriate Source and Source Type. Datetimes come from the UTC timestamp Plaso writes on each event.

TLN (Timeline): A simple 5-field pipe-delimited format with fields: Time (Unix epoch), Source, Host, User, Description. Generated by Plaso with "psort -o tln". The description field often contains a composite of "datetime; timestamp_desc; message" which is automatically parsed.

L2TTLN (Extended Timeline): A 7-field pipe-delimited extension of TLN adding Timezone and Notes fields. The Notes field typically contains filename and inode information which is automatically extracted. Generated by Plaso with "psort -o l2ttln".

Dynamic CSV: Plaso's default output format with variable columns defined by the header row. Default fields are datetime, timestamp_desc, source, source_long, message, parser, display_name, and tag. Custom fields added via Plaso's --fields and --additional_fields options are automatically mapped where possible, with unrecognized fields collected into the Extra column. Datetimes with a UTC offset are converted to UTC. Generated by Plaso with "psort -o dynamic".

macOS Unified Log: CSV and JSONL output from Mandiant's unifiedlog_iterator. Recognized by its column names (CSV) or by the boot_uuid, event_type, log_type, and process keys (JSONL). See the macOS Unified Log Import section.

mac_apt: CSV and JSONL output from ydkhatri's mac_apt (v1.36.2 tested). The SQLite (.db), TSV, and XLSX outputs are not supported. CSV files are recognized by their exact column headers and JSONL files by their exact key sets, so a file with a changed or missing column is not detected. Spotlight store files (named Spotlight-<store>.csv) are recognized by their name and key columns. Each timestamp column in a row becomes one timeline event. The source is the plugin name (for example SAFARI or TCC), and the source type is "mac_apt" followed by the output name. FsEvents times are approximate: they are the modification time of the fseventsd log file, not the time of each event. See the mac_apt Import section for the outputs and details.

MACB Notation: Timestamps are categorized using MACB notation where M = Modified, A = Accessed, C = Changed (metadata), B = Born (created). These map from the timestamp_desc field in Plaso output.

EZ Tools CSV: Output from Eric Zimmerman's forensic tools. Each tool produces CSVs with tool-specific columns. Supported tools: EvtxECmd (Windows Event Logs), PECmd (Prefetch), LECmd (LNK files), JLECmd (Jump Lists, both Automatic and Custom), AmcacheParser (multiple sub-types: Unassociated Files, Device Containers, Device PnPs, Drive Binaries, Driver Packages, ShortCuts), SrumECmd (App Timeline, Energy Usage, Network Connections, Network Usages, Push Notifications, VFU Provider), MFTECmd (NTFS MFT), and SBECmd (ShellBags). Each timestamp column in the source CSV becomes a separate timeline event with appropriate MACB notation.

Format Auto-Detection: When importing, 4n6time automatically detects the file format based on the file extension and content structure. Files with the .jsonl extension are checked as Unified Log JSONL first, then mac_apt JSONL, then Plaso JSONL; .json files as Plaso JSONL; .tln and .l2ttln files as TLN. For .csv files, the parser tries Unified Log CSV, then mac_apt CSV (recognized by exact column headers), then EZ Tools CSV (recognized by tool-specific column signatures), then L2T CSV (fixed 17 columns), then dynamic CSV (header-based).`
  }
]

function HelpDialog({ visible, onClose }) {
  const [activeSection, setActiveSection] = useState('getting-started')

  if (!visible) return null

  const section = helpSections.find(s => s.id === activeSection)

  return (
    <div className="modal-overlay" onClick={onClose}>
      <div className="help-dialog" onClick={(e) => e.stopPropagation()}>
        <div className="help-header">
          <span className="help-title">User Guide</span>
          <button className="modal-close" onClick={onClose}>x</button>
        </div>
        <div className="help-body">
          <div className="help-nav">
            {helpSections.map(s => (
              <div
                key={s.id}
                className={`help-nav-item ${activeSection === s.id ? 'active' : ''}`}
                onClick={() => setActiveSection(s.id)}
              >
                {s.title}
              </div>
            ))}
          </div>
          <div className="help-content">
            <h3>{section?.title}</h3>
            <div className="help-text">
              {section?.content.split('\n\n').map((para, i) => (
                <p key={i}>{para}</p>
              ))}
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}

export default HelpDialog
