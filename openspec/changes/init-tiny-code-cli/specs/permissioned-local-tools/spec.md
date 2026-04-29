## ADDED Requirements

### Requirement: Permission mode enforcement
The system SHALL enforce tool access using the active permission mode and the requested operation type.

#### Scenario: Block write in read-only mode
- **WHEN** a write tool is requested while the active mode is read-only
- **THEN** the system rejects the operation before any file change is applied

#### Scenario: Block shell in plan mode
- **WHEN** a shell command is requested while the active mode is plan
- **THEN** the system rejects execution and keeps the session in planning-only behavior

### Requirement: Diff before file mutation
The system SHALL present a diff preview before applying any file write or edit operation.

#### Scenario: Confirm file update
- **WHEN** a tool proposes a file modification
- **THEN** the system displays the diff and waits for `y` or `n` confirmation before writing the file

#### Scenario: Cancel file update
- **WHEN** the user responds with `n` to a proposed file modification
- **THEN** the system discards the pending change and leaves the target file unchanged

### Requirement: Workspace boundary restriction
The system SHALL restrict file operations to the current workspace by default and require confirmation for out-of-workspace access unless the active mode is unrestricted.

#### Scenario: Reject out-of-workspace file access
- **WHEN** a file tool targets a path outside the current workspace while the mode is not unrestricted
- **THEN** the system blocks the access or requires explicit confirmation before continuing

### Requirement: Controlled subAgent execution
The system SHALL provide a `subAgent` tool that executes delegated sub-tasks within the same workspace and permission boundaries as the parent session.

#### Scenario: Run delegated sub-task
- **WHEN** the agent invokes `subAgent` with a task description
- **THEN** the system runs the delegated sub-task and returns its result summary to the parent session

#### Scenario: Restrict delegated permissions
- **WHEN** the parent session is operating under a restricted permission mode
- **THEN** the `subAgent` execution inherits the same workspace and permission restrictions

### Requirement: Shell allowlist and denylist control
The system SHALL evaluate shell commands against configured allowlist and denylist rules.

#### Scenario: Allow configured shell command
- **WHEN** a shell command matches an allowlist rule and does not match a denylist rule
- **THEN** the system permits execution subject to the active permission mode

#### Scenario: Deny blocked shell command
- **WHEN** a shell command matches a denylist rule
- **THEN** the system rejects the command without execution
