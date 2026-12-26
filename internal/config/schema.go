package config

import (
	"encoding/json"
	"slices"

	"github.com/krezh/leavarr/internal/rules"
)

const urlPattern = `^https?://[^/?#@\s]+(/[^?#\s]*)?$`

var noticeHelp = map[string]string{
	NoticeLeaving:             "A title that someone requested leaves soon. Needs leaving_before and removal.",
	NoticeProtectionEnding:    "A protection ends soon. Needs ending_before.",
	NoticeProtectionDecided:   "An admin approved or denied a protection.",
	NoticeProtectionRequested: "Someone wants to protect a title. For admins.",
	NoticeLimitReached:        "More is due than one run may remove. For admins. Needs removal.",
	NoticeFailed:              "A removal or a connection failed. For admins.",
}

func urlSchema(help string) rules.Schema {
	return rules.PatternSchema(urlPattern, "This must look like http://host:port, without a login, ? or #.", help)
}

func secretSchema(help string) rules.Schema {
	schema := rules.ObjectSchema(help+" The config only says where the secret is.", rules.Schema{
		"file": rules.PatternSchema("^/", "This must be an absolute path.", "The absolute path of a file with the secret."),
		"env":  rules.TextSchema("The name of an environment variable with the secret."),
	})
	schema["minProperties"], schema["maxProperties"] = 1, 1
	return schema
}

func connectionSchema(kind string) rules.Schema {
	return rules.Schema{"type": []string{"array", "null"}, "description": "The " + kind + " servers.", "items": rules.ObjectSchema("A "+kind+" server.", rules.Schema{
		"name":    rules.TextSchema("A name that is unique among the " + kind + " servers. Rules use it as " + kind + "/name."),
		"url":     urlSchema("Where Leavarr reaches it, such as http://host:port."),
		"api_key": secretSchema("Its API key."),
	}, "name", "url", "api_key")}
}

func notificationsSchema() rules.Schema {
	var choices [][2]string
	for _, notice := range notices {
		choices = append(choices, [2]string{notice, noticeHelp[notice]})
	}
	send := rules.ListSchema("What is sent here.", rules.ChoiceSchema("What is sent.", choices...))
	personal := slices.DeleteFunc(slices.Clone(choices), func(choice [2]string) bool { return !slices.Contains(personalNotices, choice[0]) })
	schema := rules.ObjectSchema("Says what is sent where.", rules.Schema{
		"leaving_before": rules.PausePeriodSchema("How long before a requested title leaves people hear about it, such as 7d."),
		"ending_before":  rules.PausePeriodSchema("How long before a protection ends people hear about it, such as 3d."),
		"leavarr":        rules.ObjectSchema("Shows notifications behind the bell in Leavarr.", rules.Schema{"send": send}, "send"),
		"discord": rules.ListSchema("Discord channels.", rules.ObjectSchema("A channel.", rules.Schema{
			"name":    rules.TextSchema("A name that is unique among the channels."),
			"webhook": secretSchema("The URL of the channel's webhook."),
			"send":    send,
		}, "name", "webhook", "send")),
		"discord_users": rules.ObjectSchema("Private messages to people who connected their Discord account, from the bot of a Discord application. Needs leavarr and sign_in.", rules.Schema{
			"client_id":     rules.PatternSchema("^[0-9]+$", "This must be a number in quotes.", "The client ID of the application, in quotes."),
			"client_secret": secretSchema("The client secret of the application."),
			"bot_token":     secretSchema("The token of the application's bot."),
			"send":          rules.ListSchema("What people hear about.", rules.ChoiceSchema("What is sent.", personal...)),
		}, "client_id", "client_secret", "bot_token", "send"),
		"gotify": rules.ListSchema("Gotify applications.", rules.ObjectSchema("An application.", rules.Schema{
			"name":  rules.TextSchema("A name that is unique among the applications."),
			"url":   urlSchema("Where Leavarr reaches the Gotify server."),
			"token": secretSchema("The token of the application."),
			"send":  send,
		}, "name", "url", "token", "send")),
	})
	schema["anyOf"] = []rules.Schema{
		{"required": []string{"leavarr"}}, {"required": []string{"discord"}}, {"required": []string{"gotify"}},
	}
	schema["dependencies"] = rules.Schema{"discord_users": []string{"leavarr"}}
	return schema
}

func signInSchema() rules.Schema {
	address := rules.PatternSchema(`^https?://[^/?#@\s]+/?$`, "This must look like https://leavarr.example, without a path.", "Where people open Leavarr, without a path.")
	return rules.ObjectSchema("Says who can open Leavarr. Without it, only this computer can.", rules.Schema{
		"url":     address,
		"session": rules.PausePeriodSchema("How long people stay signed in, such as 30d."),
		"servers": rules.Schema{"type": "array", "uniqueItems": true, "items": rules.ServerSchema(), "description": "The media servers whose users can sign in. Use [] if only admins can."},
		"sso": rules.ObjectSchema("The OpenID Connect provider that admins sign in with.", rules.Schema{
			"name":          rules.TextSchema("The name on the button."),
			"issuer":        urlSchema("The issuer URL of the provider."),
			"client_id":     rules.TextSchema("The client ID."),
			"client_secret": secretSchema("The client secret."),
			"groups_claim":  rules.TextSchema("The claim that has someone's groups."),
			"admin_group":   rules.TextSchema("The group whose members are admins."),
		}, "name", "issuer", "client_id", "client_secret", "groups_claim", "admin_group"),
	}, "url", "session", "servers", "sso")
}

// Schema returns the JSON Schema of the config file. Editors use it to complete
// and check the file. Parse finds more mistakes, such as a rule for a connection
// that isn't there.
func Schema() ([]byte, error) {
	connections := rules.Schema{}
	for _, kind := range []string{"plex", "jellyfin", "sonarr", "radarr", "tracearr", "seerr", "qbittorrent"} {
		connections[kind] = connectionSchema(kind)
	}
	durations := rules.ListSchema("The lengths of time to choose from, besides forever.", rules.PausePeriodSchema("A length of time such as 30d, 8w, 6mo or 1y."))
	durations["uniqueItems"] = true

	schema := rules.ObjectSchema("The config file of Leavarr.", rules.Schema{
		"database":   rules.ObjectSchema("The PostgreSQL database that keeps all data.", rules.Schema{"url": secretSchema("The URL with the login.")}, "url"),
		"sign_in":    signInSchema(),
		"protection": rules.ObjectSchema("Says how people can protect titles.", rules.Schema{"durations": durations}, "durations"),
		"removal": rules.ObjectSchema("Lets Leavarr remove titles. Without it, nothing is removed.", rules.Schema{
			"max_titles": rules.Schema{"type": "integer", "minimum": 1, "description": "How many titles one run may remove without an admin."},
			"max_size":   rules.SizeSchema("How much one run may remove without an admin, such as 500 GB."),
		}, "max_titles", "max_size"),
		"time_left_icon": iconSchema(),
		"notifications":  notificationsSchema(),
		"webhooks":       webhooksSchema(),
		"load_every":     rules.PausePeriodSchema("How often everything loads again, such as 2h. Without it, only at the start and when an admin asks."),
		"connections":    rules.ObjectSchema("The services Leavarr talks to.", connections),
		"rules":          rules.Schema{"type": "array", "items": rules.Schema{"$ref": "#/definitions/rule"}, "description": "Decide which titles leave."},
	}, "database")
	schema["$schema"] = "http://json-schema.org/draft-07/schema#"
	schema["title"] = "Leavarr"
	schema["definitions"] = rules.Schemas()
	schema["dependencies"] = rules.Schema{"removal": []string{"load_every"}, "time_left_icon": []string{"removal"}}
	data, err := json.MarshalIndent(schema, "", "  ")
	return append(data, '\n'), err
}
