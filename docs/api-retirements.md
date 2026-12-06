# Retired API commands

The CLI no longer registers Videos (retired September 24, 2026), Assistants
and Threads (August 26), or Evals (November 30), including colon-form aliases.
Use Responses and Conversations in place of Assistants, and Promptfoo for evals.
There is no direct Videos replacement.

Saved-prompt flags (`--prompt` and `--prompt.id`, `--prompt.variables`,
`--prompt.version`) are removed from Responses and Realtime calls. Put prompt
content in application code and send ordinary input or instructions instead.
Image and audio text prompts and prompt-cache controls remain supported.

ChatKit commands and file-upload purpose suggestions are unchanged. Agent Builder
retirement does not by itself establish shutdown of the ChatKit session endpoint;
Evals retirement does not establish rejection of the Files API's `evals` purpose.
No additional fine-tuning removal is included: the remaining self-serve job-creation
shutdown is scheduled for December 15, 2026, after this audit (December 6).
The `assistants` file purpose remains available for vector-store ingestion.

Sources: [API retirements](https://developers.openai.com/api/docs/deprecations),
[prompt-object shutdown and migration](https://developers.openai.com/api/docs/guides/prompting/migrate-from-prompt-object),
[ChatKit migration](https://developers.openai.com/api/docs/guides/chatkit).
