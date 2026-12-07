package skills

import (
	"context"
	"os"
	"strings"

	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

// Choose loads the active project's skills. Version discovery runs only for
// the chosen skill and shares the same project, headers and transport.
func Choose(ctx context.Context, client *openai.Client, opts []option.RequestOption) (Selection, error) {
	catalog := []openai.Skill{}
	defaults := map[string]string{}
	items := client.Skills.ListAutoPaging(ctx, openai.SkillListParams{}, opts...)
	for items.Next() {
		skill := items.Current()
		if defaults[skill.ID] != "" || !validID(skill.ID) || strings.TrimSpace(skill.Name) == "" ||
			!numbered(skill.DefaultVersion) || !numbered(skill.LatestVersion) {
			return Selection{}, &commands.LocalError{Message: "Could not read the skill list. Check openai skills list and try again."}
		}
		defaults[skill.ID] = skill.DefaultVersion
		catalog = append(catalog, skill)
	}
	if err := items.Err(); err != nil {
		return Selection{}, err
	}
	if len(catalog) == 0 {
		return Selection{}, &commands.LocalError{Message: "No skills in this project. Upload a folder with openai skills create --files PATH."}
	}
	return pick(ctx, os.Stdin, os.Stdout, catalog, func(ctx context.Context, id string) ([]openai.SkillVersion, error) {
		return listVersions(ctx, client, opts, id, defaults[id])
	})
}

func listVersions(ctx context.Context, client *openai.Client, opts []option.RequestOption, id, defaultVersion string) ([]openai.SkillVersion, error) {
	var versions []openai.SkillVersion
	seen := map[string]bool{}
	items := client.Skills.Versions.ListAutoPaging(ctx, id, openai.SkillVersionListParams{}, opts...)
	for items.Next() {
		version := items.Current()
		if version.SkillID != id || !numbered(version.Version) || seen[version.Version] {
			return nil, &commands.LocalError{Message: "Could not read skill versions. Check openai skills versions list and try again."}
		}
		seen[version.Version] = true
		versions = append(versions, version)
	}
	if err := items.Err(); err != nil {
		return nil, err
	}
	if !seen[defaultVersion] {
		return nil, &commands.LocalError{Message: "The default version is unavailable. Check openai skills list and choose an available skill."}
	}
	return versions, nil
}
