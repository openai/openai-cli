# Replay a Decisions Playground request in the CLI

Decisions answers classification questions about text or images. For example, it can route a support ticket, flag damage, and score severity in one request.

1. Open the [Decisions Playground](https://platform.openai.com/decisions) and configure a decision.
2. Open **Code** and select **JSON** in **View code**.
3. Click **Copy code**.
4. Paste the JSON into `request.json`.
5. Configure `OPENAI_API_KEY` with a key for the same project.
6. Run this command in Bash or Zsh.

```bash
OPENAI_UNTRUSTED_STDIN=true openai --format json decisions create < request.json
```

The shell reads the saved request from disk. `OPENAI_UNTRUSTED_STDIN=true` keeps strings starting with `@` literal.

## Try it with a sample ticket

Save this example as `request.json` and run the same command.

```json
{
  "model": "gpt-6-luna",
  "input": "@support The screen arrived cracked. Can I get a replacement?",
  "questions": [
    {
      "type": "choice",
      "name": "team",
      "instructions": "Which team should handle this ticket?",
      "choices": [{"value": "returns"}, {"value": "billing"}]
    },
    {
      "type": "predicate",
      "name": "damaged",
      "instructions": "Does the ticket report damage?"
    },
    {
      "type": "score",
      "name": "severity",
      "instructions": "How severe is the problem?",
      "levels": [{"label": "low"}, {"label": "high"}]
    }
  ]
}
```

The `answers` array follows the question order. If you named a question, its answer includes that `name`.
For the routing question, read `answers[0].choice`. Check `answers[0].type` first because the model can refuse a question.

See the [Decisions API guide](https://developers.openai.com/api/docs/guides/decisions) for answer types and supported inputs.
