package clihelp

import (
	"context"

	"github.com/urfave/cli/v3"
)

const pipingHelp = `{{$run := call (index .Metadata "bash-invocation") .}}Shell input and output
{{if $run}}
Examples use Bash or Zsh.
{{if eq $run "go run ./cmd/openai"}}Run these examples from the CLI repository root.
{{end}}
TOKENIZER
   Pipe UTF-8 text into view to open the editor in your terminal.
       {{suggestFor . (printf "printf hello | %s tokenizer view" $run) "bash" "zsh"}}
   Use count -n for the token count or count --transform input_bytes for bytes.
       {{suggestFor . (printf "printf hello | %s tokenizer count -n" $run) "bash" "zsh"}}
   Use inspect --format json for token IDs and byte boundaries.
       {{suggestFor . (printf "printf hello | %s tokenizer inspect --format json" $run) "bash" "zsh"}}

API REQUESTS
   Ask about piped text and print just the answer.
       {{suggestFor . (printf "printf hello | %s ask 'Translate to Spanish'" $run) "bash" "zsh"}}
   Use @- for one text field, or --file - for an upload that accepts stdin.
   Replace MODEL with your model ID.
       {{suggestFor . (printf "%s responses create --model MODEL --input @- < prompt.txt" $run) "bash" "zsh"}}
       {{suggestFor . (printf "%s files create --purpose user_data --file - < notes.txt" $run) "bash" "zsh"}}
   Use --request-file for responses create, responses input-tokens count,
   chat completions create, decisions create and chat completions export filters.
   Automatic detection can miss delayed input and omit settings or filters.
   Use --request-file - to wait for the producer to close the pipe.
       {{suggestFor . (call (index .Metadata "request-pipe-example") $run "responses create") "bash" "zsh"}}
{{with $native := index .Root.Metadata "help-native-invocation"}}{{if ne $native $run}}   In your current shell, use this command.
       {{suggestFor $ (call (index $.Metadata "request-pipe-example") $native "responses create") "fish" "pwsh"}}
{{end}}{{end}}   Explicit flags override matching fields.
   For other commands accepting whole requests, finish writing the file before redirecting it.
       {{suggestFor . (printf "%s embeddings create < request.json" $run) "bash" "zsh"}}
   Set OPENAI_UNTRUSTED_STDIN=true when the request comes from an untrusted source.

SCRIPT OUTPUT
   Use --format json for structured results. For API lists, use --format jsonl for one item per line.
   Results go to stdout. Errors go to stderr.
       {{suggestFor . (printf "%s models list --format jsonl" $run) "bash" "zsh"}}
{{else}}
Use a printable executable path to copy the Bash and zsh pipeline examples.
{{end}}`

func requestPipeExample(invocation, path string) string {
	if invocation == "" {
		return ""
	}
	var body string
	switch path {
	case "responses create":
		body = `{"model":"gpt-6-luna","input":"Say hello"}`
	case "chat completions create", "chat:completions create":
		body = `{"model":"gpt-6-luna","messages":[{"role":"user","content":"Say hello"}]}`
	case "decisions create":
		body = `{"model":"gpt-6-luna","input":"Cracked screen","questions":[{"type":"predicate","instructions":"Damaged item"}]}`
	default:
		return ""
	}
	return "echo '" + body + "' | " + invocation + " " + path + " --request-file -"
}

func pipingGuide() *cli.Command {
	return &cli.Command{
		Name: "piping", Usage: "Pipe input and choose output for scripts", HideHelpCommand: true,
		Metadata: map[string]any{
			"help-guide": true, "request-pipe-example": requestPipeExample,
			"bash-invocation": func(command *cli.Command) string {
				root := command.Root()
				run, _ := root.Metadata["help-invocation"].(string)
				_, bash := ShellInvocations(root, run, "bash")
				return bash
			},
		},
		CustomHelpTemplate: pipingHelp,
		Action: func(_ context.Context, command *cli.Command) error {
			if command.Args().Present() {
				return &UnknownTopicError{Parent: command, Topic: command.Args().First()}
			}
			cli.HelpPrinter(command.Root().Writer, pipingHelp, command)
			return nil
		},
	}
}
