## ADDED Requirements

### Requirement: Safe batch-list mutation and clear batch selection presentation
The SFTP drawer SHALL safely remove any queued local source from the batch upload list without panicking during list rendering, SHALL render batch row checkboxes without duplicating the entry filename, and SHALL visually highlight the batch-mode toggle when active.

#### Scenario: Removing a non-last queued upload item succeeds safely
- **WHEN** the batch upload dialog lists two or more local paths and the user clicks remove on a non-last item
- **THEN** the item SHALL be removed cleanly without panicking and the remaining items SHALL render intact

#### Scenario: Batch mode renders single filename and active toggle state
- **WHEN** the user enables batch mode in the SFTP drawer
- **THEN** the header batch button SHALL display an active selected style and each selectable row SHALL display its filename once alongside an accessible checkbox

### Requirement: Batch transfer feedback, review clarity, and chmod ergonomics
The SFTP drawer SHALL surface a toast notification upon batch transfer completion, SHALL show a visual progress bar during batch execution and a dismissible result summary, SHALL present a clear item summary in zero-conflict batch reviews with a right-aligned dialog footer, and SHALL provide quick octal presets and a primary confirm action in the permissions dialog.

#### Scenario: Completed batch upload notifies user despite directory reload
- **WHEN** a batch upload finishes and triggers a remote directory refresh
- **THEN** the application SHALL emit a toast summarizing succeeded, skipped, and failed items so completion feedback is not lost

#### Scenario: Permissions dialog provides quick presets and keyboard submission
- **WHEN** the user opens the change-permissions dialog on a remote entry
- **THEN** the octal input SHALL auto-focus, support Enter-to-submit, offer common presets (`600`, `644`, `755`), and use primary confirmation styling
