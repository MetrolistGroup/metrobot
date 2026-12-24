package discord

import "github.com/disgoorg/disgo/discord"

type commandOption = discord.ApplicationCommandOption

func slashCommand(name, description string, options ...commandOption) discord.SlashCommandCreate {
	return discord.SlashCommandCreate{Name: name, Description: description, Options: options}
}

func textOption(name, description string) commandOption {
	return discord.ApplicationCommandOptionString{Name: name, Description: description, Required: true}
}

func optionalTextOption(name, description string) commandOption {
	return discord.ApplicationCommandOptionString{Name: name, Description: description}
}

func noteDescriptionOption(description string, required bool) commandOption {
	return discord.ApplicationCommandOptionString{Name: "short_desc", Description: description, Required: required, MaxLength: ptr(160)}
}

func searchOption(name, description string) commandOption {
	return discord.ApplicationCommandOptionString{Name: name, Description: description, Required: true, Autocomplete: true, MaxLength: ptr(100)}
}

func compareOptions(description string) []commandOption {
	return []commandOption{searchOption("first", "First "+description), searchOption("second", "Second "+description)}
}

func userOption(description string) commandOption {
	return discord.ApplicationCommandOptionUser{Name: "user", Description: description, Required: true}
}

func stayOption() commandOption {
	return discord.ApplicationCommandOptionBool{Name: "stay", Description: "Keep message permanently (Manage Messages)"}
}

func applicationCommands() []discord.ApplicationCommandCreate {
	return []discord.ApplicationCommandCreate{
		slashCommand("help", "Show available commands"),
		slashCommand("gsm", "Look up phone specifications on GSMArena", searchOption("search", "Phone name")),
		slashCommand("nanoreview", "Look up phones, CPUs, GPUs, laptops and SoCs on NanoReview", searchOption("search", "Product name")),
		slashCommand("technicalcity", "Look up CPU and GPU specs on Technical City", searchOption("search", "CPU or GPU name")),
		slashCommand("gsmcompare", "Compare two phones on GSMArena", compareOptions("Phone name")...),
		slashCommand("nanoreviewcompare", "Compare two phones, CPUs, GPUs or SoCs on NanoReview", compareOptions("Product name")...),
		slashCommand("technicalcitycompare", "Compare two CPUs or GPUs on Technical City", compareOptions("CPU or GPU name")...),
		slashCommand("ctx-reset", "Forget Garmin context before this point in this channel (Manage Messages)"),
		slashCommand("quote", "Turn the previous message into a quote image"),
		discord.MessageCommandCreate{Name: "Clip"},
		discord.MessageCommandCreate{Name: "OCR Translate"},
		slashCommand("nuke", "Nuke a user's avatar in a cartoon GIF", userOption("User to nuke")),

		slashCommand("notes", "List all available notes"),
		slashCommand("note", "Show a note, or add one with a description and content",
			textOption("name", "Note name without spaces"),
			noteDescriptionOption("Short description (required when adding)", false),
			optionalTextOption("content", "Multi-line content (required when adding)"),
			stayOption()),
		slashCommand("addnote", "Add a new note (Manage Server)",
			textOption("name", "Note name"),
			noteDescriptionOption("Short description", true),
			textOption("content", "Multi-line note content")),
		slashCommand("editnote", "Edit an existing note (Manage Server)",
			textOption("name", "Note name"),
			noteDescriptionOption("New short description", true),
			textOption("content", "New multi-line content")),
		slashCommand("renamenote", "Rename an existing note (Manage Server)",
			textOption("name", "Current note name"),
			textOption("new_name", "New note name without spaces")),
		slashCommand("delnote", "Delete a note (Manage Server)", textOption("name", "Note name")),

		slashCommand("version", "Show release info", optionalTextOption("version", "Version tag (default: latest)"), stayOption()),
		slashCommand("latest", "Show the latest release"),
		slashCommand("actions", "Show Metrolist nightly downloads", stayOption()),

		slashCommand("ban", "Permanently ban a user (Ban Members)", userOption("User to ban"), textOption("reason", "Ban reason")),
		slashCommand("dban", "Ban a user and delete their messages (Ban Members)", userOption("User to ban"), textOption("reason", "Ban reason")),
		slashCommand("tban", "Temporarily ban a user (Ban Members)",
			userOption("User to ban"), textOption("duration", "Ban duration (e.g. 1h, 2d, 1mon)"), textOption("reason", "Ban reason")),
		slashCommand("sban", "Softban a user (Ban Members)", userOption("User to softban"), textOption("reason", "Softban reason")),
		slashCommand("kick", "Kick a user (Kick Members)", userOption("User to kick"), textOption("reason", "Kick reason")),
		slashCommand("mute", "Temporarily mute a user (Moderate Members)",
			userOption("User to mute"), textOption("duration", "Mute duration (e.g. 10m, 1h, 7d)"), textOption("reason", "Mute reason")),
		slashCommand("timeout", "Timeout a user (Moderate Members)",
			userOption("User to timeout"), textOption("duration", "Timeout duration (e.g. 10m, 1h, 7d)"), textOption("reason", "Timeout reason")),
		slashCommand("warn", "Warn a user (Moderate Members)", userOption("User to warn"), textOption("reason", "Warning reason")),
		slashCommand("warnings", "Show warnings for a user", userOption("User to check")),
		slashCommand("unwarn", "Remove a warning from a user (Moderate Members)",
			userOption("User to unwarn"),
			discord.ApplicationCommandOptionInt{Name: "id", Description: "Warning ID (starts at 1)", Required: true, Autocomplete: true}),

		slashCommand("dehoist", "Dehoist a user or rerun dehoisting across the server (Manage Nicknames)",
			discord.ApplicationCommandOptionUser{Name: "user", Description: "User to dehoist (omit to rerun all untouched server names)"},
			discord.ApplicationCommandOptionBool{Name: "dry", Description: "Preview changes without applying them"}),
		slashCommand("approvenick", "Allow a user's next nickname change without dehoisting (Manage Nicknames)",
			userOption("User whose next nickname change should be allowed")),
		slashCommand("bulkrole", "Add one role to multiple users",
			discord.ApplicationCommandOptionRole{Name: "role", Description: "Role to add", Required: true},
			textOption("users", "Space- or comma-separated usernames, mentions, or IDs")),
		slashCommand("memory", "Manage Metrobot AI memory (Manage Server)",
			discord.ApplicationCommandOptionSubCommand{Name: "view", Description: "View Metrobot's memory"},
			discord.ApplicationCommandOptionSubCommand{Name: "append", Description: "Append Markdown to Metrobot's memory",
				Options: []commandOption{textOption("content", "Markdown to remember")}},
			discord.ApplicationCommandOptionSubCommand{Name: "replace", Description: "Replace Metrobot's memory",
				Options: []commandOption{textOption("content", "Complete replacement Markdown")}},
			discord.ApplicationCommandOptionSubCommand{Name: "clear", Description: "Clear Metrobot's memory"}),

		slashCommand("ping", "Check latency to various services"),
		slashCommand("purge", "Delete recent messages from the current channel (Manage Messages)",
			discord.ApplicationCommandOptionInt{Name: "count", Description: "Number of messages to delete (alternative to replying)", MinValue: ptr(1), MaxValue: ptr(100)}),
		slashCommand("scanreactions", "Scan the last 100 channel messages for prohibited reactions (Manage Messages)"),
		slashCommand("refreshstarboard", "Refresh all starboard entries by rechecking star counts (Manage Server)"),
	}
}
