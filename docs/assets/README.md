# README media

- `banner.svg`, `pipeline.svg`, `gate.svg`: hand-written animated SVGs.
- `demo.gif`: real dashboard run in mock mode (Run demo, verdicts landing, then KILL SWITCH).
- `screens/`: stills from the same run.

To re-record, start the daemon with `KG_MOCK_LLM=true` and a throwaway `KG_DATA_DIR`, run the dashboard, and capture 1280x800. Keep the guardian token off screen.
