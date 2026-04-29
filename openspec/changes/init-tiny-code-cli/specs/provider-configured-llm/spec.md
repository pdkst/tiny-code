## ADDED Requirements

### Requirement: Configured provider selection
The system SHALL load the active LLM provider and model configuration from JSON configuration without requiring runtime provider switching commands.

#### Scenario: Load provider from configuration
- **WHEN** the application starts with a valid configuration file
- **THEN** the system selects the configured provider and model for subsequent requests

### Requirement: Direct HTTP provider clients
The system SHALL communicate with Anthropic and OpenAI using internal HTTP clients rather than official SDKs.

#### Scenario: Send provider request over HTTP
- **WHEN** the agent submits a model request
- **THEN** the system sends an HTTP request to the configured provider endpoint using the provider-specific wire format

### Requirement: Streaming response normalization
The system SHALL normalize streaming responses from supported providers into a shared internal event stream.

#### Scenario: Stream assistant output
- **WHEN** the provider returns a streaming response
- **THEN** the system converts provider-specific stream events into internal text events that can be rendered incrementally in the TUI
