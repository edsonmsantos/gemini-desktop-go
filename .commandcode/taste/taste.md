# Taste

- Wants all responses in Brazilian Portuguese (pt-BR). Confidence: 0.95
- Wants requested actions executed immediately instead of announced/promised in preamble ("faça o build agora" after narrating intent). Confidence: 0.6
- Expects the current request to be finished before the assistant moves on to another topic; abandoned mid-task work gets called out ("pare, primeiro resolva: ..."). Confidence: 0.6
- Subprocess spawns from GUI apps must not flash visible console windows on Windows (hide them, e.g. CREATE_NO_WINDOW/HideWindow). Confidence: 0.6
- Side effects that make the app usable (app assets the UI points at, registering its MCP server in the agent, injecting usage instructions) must be provisioned idempotently on every app start — never assumed to already exist and never left to manual user setup; if the dependency is missing, the app should hand the install instructions to the agent itself. Confidence: 0.6
