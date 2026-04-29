## ADDED Requirements

### Requirement: Project-local runtime storage
The system SHALL store runtime data inside a `.tinycode/` directory in the current project.

#### Scenario: Initialize runtime directories
- **WHEN** the application starts in a project without `.tinycode/`
- **THEN** the system creates the required runtime directories for sessions, logs, cache, and state

### Requirement: Default configuration generation
The system SHALL be able to generate a default JSON configuration file for users to edit.

#### Scenario: Create default configuration file
- **WHEN** the application detects that the expected configuration file does not exist and initialization requires one
- **THEN** the system writes a default JSON configuration template containing provider, model, mode, and shell rule fields

### Requirement: Session persistence
The system SHALL persist session state in project-local storage so that runtime context can be saved between interactions.

#### Scenario: Save session snapshot
- **WHEN** a conversation turn completes
- **THEN** the system writes the current session state to `.tinycode/sessions/` or `.tinycode/state/`
