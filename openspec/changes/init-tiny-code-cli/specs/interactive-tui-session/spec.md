## ADDED Requirements

### Requirement: Interactive TUI session loop
The system SHALL provide a terminal TUI session that starts from the `tiny-code` command and allows users to conduct multi-turn conversations in a single running session.

#### Scenario: Start interactive session
- **WHEN** the user runs `tiny-code`
- **THEN** the system starts a TUI session loop instead of exiting immediately

#### Scenario: Continue multi-turn interaction
- **WHEN** the user submits multiple prompts in the same running session
- **THEN** the system preserves the conversation in session state and renders subsequent assistant responses in the same TUI

### Requirement: Session UI status visibility
The system SHALL display current runtime status in the TUI, including active model, working directory, and current permission mode.

#### Scenario: Show status bar
- **WHEN** the TUI is active
- **THEN** the interface shows the configured model, workspace path, and permission mode in a visible status region

### Requirement: Interrupt active operation with Esc
The system SHALL allow the user to interrupt the current active generation or tool execution by pressing `Esc` in the TUI.

#### Scenario: Interrupt streaming response
- **WHEN** the assistant is streaming output and the user presses `Esc`
- **THEN** the system cancels the active stream and returns the TUI to an idle input-ready state

#### Scenario: Interrupt running tool
- **WHEN** a cancellable tool operation is running and the user presses `Esc`
- **THEN** the system sends a cancellation signal, stops the active operation when possible, and surfaces that the task was interrupted

### Requirement: Slash command support
The system SHALL support slash commands for core session operations.

#### Scenario: Show help
- **WHEN** the user enters `/help`
- **THEN** the system displays the supported slash commands and their meanings

#### Scenario: Clear session context
- **WHEN** the user enters `/clear`
- **THEN** the system clears the current conversation context and starts a fresh session state

#### Scenario: Exit session
- **WHEN** the user enters `/exit`
- **THEN** the system closes the TUI session cleanly
