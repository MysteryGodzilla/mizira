// Copyright (C) 2023-2026 Alex Schlessinger and soulshack contributors
// Modified 2026 by BareMetal
// SPDX-License-Identifier: GPL-3.0-only

package config

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/urfave/cli/v3"
	"gopkg.in/yaml.v3"
)

type Configuration struct {
	Server *ServerConfig
	// Networks is every network the process should connect to. Always has
	// at least one entry; on the single-network path it holds Server alone.
	Networks []*ServerConfig
	Bot      *BotConfig
	Model    *ModelConfig
	Session  *SessionConfig
	API      *APIConfig
}

type ServerConfig struct {
	// Name identifies the network.
	Name string
	// ResponsePrefix overrides Bot.ResponsePrefix on this network. A pointer, so an explicit ""
	// clears the prefix instead of inheriting it.
	ResponsePrefix *string
	Nick           string
	Server         string
	Port           int
	Channel        string
	ChannelKey     string
	SSL            bool
	TLSInsecure    bool
	SASLNick       string
	SASLPass       string
	ServerPass     string
}

type BotConfig struct {
	Admins             []string
	Verbose            bool
	LogLevel           string // debug, info, warn, error
	LogFormat          string // text, json
	Addressed          bool
	Trigger            string
	ResponsePrefix     string
	Prompt             string
	Greeting           string
	OpWatcher          bool
	OpWatcherTemplate  string
	Tools              []string
	AdminTools         []string
	ShowThinkingAction bool
	ShowToolActions    bool
	URLWatcher         bool
	URLWatcherSilent   bool
	Sandbox            bool
	IgnorePrivate      bool
	// ConsoleOnly starts the console without joining IRC, to look things over with her offline.
	ConsoleOnly bool
	// PartUnlisted makes the bot leave channels other than Server.Channel. Off by default: on a
	// server where the bot shares its owner's nick, a PART can pull the owner out too.
	PartUnlisted bool
	// BotPrefixes mark lines written by other bots. Bots there often share their owner's nick,
	// so the line prefix (e.g. "[metalai]") is the only reliable sign.
	BotPrefixes []string
	// BotNicks are bots with their own account (and so their own nick); every line from them
	// is a bot line, prefix or not.
	BotNicks []string
	// BotReplyLimit caps replies to bot lines in a row per channel; a human line or
	// BotCooldown without bot replies resets it. 0 means never reply to bots.
	BotReplyLimit int
	BotCooldown   time.Duration
	// LogFile is where logs are also written as JSON (relative = inside DataDir; "" or "off" =
	// console only). It rotates at LogMaxSizeMB, keeping LogKeep old files.
	// CommandsNeedName makes +commands work only when addressed by name ("Mizira +stop"), so a
	// bare "+help" meant for another bot with the same prefix doesn't trigger this one too.
	CommandsNeedName bool
	// MaxReplyLines caps the IRC lines one model reply may post (0 = no cap).
	MaxReplyLines int
	LogFile       string
	LogMaxSizeMB  int
	LogKeep       int
	// Flood protection: more than FloodMessages from one nick within
	// FloodWindow auto-ignores them for FloodTimeout. 0 messages disables it.
	FloodMessages int
	FloodWindow   time.Duration
	FloodTimeout  time.Duration

	// ScreenNicks are screened by a classifier before the model sees them; a refused
	// message never enters the session.
	ScreenNicks   []string
	ScreenRefusal string
	SelfHarmReply string // said instead of ScreenRefusal when a refused message speaks of self-harm; "" uses ScreenRefusal
	IgnoreNotice  string // posted when screening ignores someone; {nick}, {minutes}, {reason}; "" posts nothing
	// ScreenAll screens everyone but admins, in and out, as if each were in ScreenNicks and FilterNicks.
	ScreenAll bool

	FilterNicks []string

	// PromptFloor prepends the operator's non-negotiable rules to any prompt a
	// user sets with +prompt. Off only for testing what a persona does unguarded.
	PromptFloor bool
	// DataDir holds runtime state: memories, reminders, ignores, overrides.
	DataDir string
	// MaxConcurrent is how many requests may run at once, across all networks.
	MaxConcurrent int
	// AdminListen and AdminToken serve the operator page; it stays off unless both are set.
	AdminListen string
	AdminToken  string
	// StatusToken opens only the console's read-only status bridge, for a dashboard.
	StatusToken string
	// Sign-in through an auth proxy instead of the token; see admin.Config.
	AdminTrustedProxies []string
	AdminUsers          []string
	AdminUserHeader     string
	AdminHosts          []string
	// PluginLib is put on PYTHONPATH so tools can import metald_tools.
	PluginLib     string
	CommandPrefix string

	// Every model-facing prompt is overridable; defaults live in prompts.go.
	FloorPrompt        string
	GatekeeperPreamble string
	GatekeeperPolicy   string
	ClassifyPreamble   string
	ReplyScreenPolicy  string
	MemoryPolicy       string
	MemoryFrame        string
	RecapPrompt        string
	RecapFrame         string
	BacklogFrame       string
	RelevantFrame      string
	ToolRetryNote      string
	EmptyReplyNote     string
	TaskPrompt         string
	GoalPrompt         string
	GoalRoundPrompt    string
	GoalVerifyPrompt   string
	DelegatePrompt     string
	ClaimNudge         string
	QuotedPolicy       string
	RoomMemoryFrame    string
	SelfNotePrompt     string // proposes notes about the bot from a folded stretch of chat; {name} is replaced
	PeopleNotePrompt   string // the same for facts about the people who spoke; {name} is replaced
	SelfNotes          bool   // propose self-notes when channel chat is folded into the recap
	CompactPrompt      string // merges one subject's memories into a shorter list for the operator to review; {subject} is replaced
	RoomMemoryLimit    int    // room facts (about the channel and about the bot) sent with each request
	MemoryPerSubject   int    // memories one subject may hold; a save past it is refused
	LoreFadeDays       int    // days a lore memory may go unused before it stops being sent unasked (0 = never)
	LookMergePrompt    string // merges a new look into the one held; {subject} is replaced
	SortPrompt         string // suggests a kind, subject and others for unsorted memories, for the operator to review
	PresenceFrame      string // heads the list of who is in the channel, sent when it changes
	TimeFrame          string // heads the current time, sent with each message
}

type ModelConfig struct {
	Model          string
	MaxTokens      int
	Temperature    float32
	Sampling       map[string]float64 // SamplingKeys that are set; replaced whole, never edited in place
	ThinkingEffort string             // off, low, medium, high
	Stream         bool               // true = streaming (default), false = non-streaming
}

type SessionConfig struct {
	ChunkMax      int
	MaxContext    int
	TTL           time.Duration
	Backlog       int           // unaddressed channel lines handed to the next request; 0 = off
	BacklogWindow time.Duration // how far back those lines may reach
	RecapMax      int           // character limit of a channel recap
	HistoryDays   int           // days of chat kept searchable; 0 = no chat log
	MaxIterations int           // model calls one request may make, tool rounds included

	TaskMaxTime       time.Duration // wall clock for one background task
	TaskMaxIterations int           // model calls one background task may make
	TaskMaxTokens     int           // output one model call in background work may produce
	TaskDailyLimit    int           // background tasks a non-admin may start per day; 0 = none
	TaskMaxActive     int           // queued or running tasks a non-admin may have at once

	GoalMaxRuns        int           // rounds a goal may take
	GoalMaxTime        time.Duration // total time a goal's rounds may take
	GoalDeadline       time.Duration // how long after it starts a goal must be done
	GoalUpdateInterval time.Duration // least time between a goal's progress lines in the channel
}

type APIConfig struct {
	Timeout      time.Duration
	OpenAIKey    string
	OpenAIURL    string
	AnthropicKey string
	GeminiKey    string
	OllamaURL    string
	OllamaKey    string
}

// YamlSource implements cli.ValueSource for a map loaded from YAML
type YamlSource struct {
	data map[string]any
	key  string
}

func (y *YamlSource) Lookup() (string, bool) {
	if v, ok := y.data[y.key]; ok {
		// Handle slices by joining with comma
		if slice, ok := v.([]any); ok {
			var strs []string
			for _, item := range slice {
				strs = append(strs, fmt.Sprintf("%v", item))
			}
			return strings.Join(strs, ","), true
		}
		return fmt.Sprintf("%v", v), true
	}
	return "", false
}

func (y *YamlSource) String() string   { return "yaml" }
func (y *YamlSource) GoString() string { return "yaml" }

func GetFlags() []cli.Flag {
	// Pre-parse config path
	configPath := getConfigPath()
	var configData map[string]any
	if configPath != "" {
		data, err := os.ReadFile(configPath)
		if err == nil {
			if err := yaml.Unmarshal(data, &configData); err != nil {
				slog.Error("config_parse_failed", "path", configPath, "error", err.Error())
				os.Exit(1)
			}
			vars, err := ToolEnv(configData["env"])
			if err != nil {
				slog.Error("config_env_invalid", "path", configPath, "error", err.Error())
				os.Exit(1)
			}
			if len(vars) > 0 {
				set, fromEnv := ExportToolEnv(vars)
				slog.Info("tool_env_loaded", "from_config", len(set), "kept_from_environment", strings.Join(fromEnv, ","))
			}
			delete(configData, "env")
		} else {
			fmt.Fprintf(os.Stderr, "Warning: failed to read config file %s: %v\n", configPath, err)
		}
	}

	// Helper to create sources: EnvVar > YAML > Default
	src := func(key string, env ...string) cli.ValueSourceChain {
		chain := cli.ValueSourceChain{}
		for _, e := range env {
			chain.Chain = append(chain.Chain, cli.EnvVar(e))
		}
		if configData != nil {
			chain.Chain = append(chain.Chain, &YamlSource{data: configData, key: key})
		}
		return chain
	}

	return []cli.Flag{
		// Config file
		&cli.StringFlag{Name: "config", Aliases: []string{"b"}, Usage: "use the named configuration file", Sources: cli.EnvVars("METALD_CONFIG")},

		// IRC Client Configuration
		&cli.StringFlag{Name: "nick", Aliases: []string{"n"}, Value: "metald", Usage: "bot's nickname on the irc server", Sources: src("nick", "METALD_NICK")},
		&cli.StringFlag{Name: "server", Aliases: []string{"s"}, Value: "localhost", Usage: "irc server address", Sources: src("server", "METALD_SERVER")},
		&cli.BoolFlag{Name: "tls", Aliases: []string{"e"}, Usage: "enable TLS for the IRC connection", Sources: src("tls", "METALD_TLS")},
		&cli.BoolFlag{Name: "tlsinsecure", Usage: "skip TLS certificate verification", Sources: src("tlsinsecure", "METALD_TLSINSECURE")},
		&cli.IntFlag{Name: "port", Aliases: []string{"p"}, Value: 6667, Usage: "irc server port", Sources: src("port", "METALD_PORT")},
		&cli.StringFlag{Name: "channel", Aliases: []string{"c"}, Usage: "irc channel to join", Sources: src("channel", "METALD_CHANNEL")},
		&cli.StringFlag{Name: "channelkey", Usage: "channel key (password) for joining", Sources: src("channelkey", "METALD_CHANNELKEY")},
		&cli.StringFlag{Name: "saslnick", Usage: "nick used for SASL", Sources: src("saslnick", "METALD_SASLNICK")},
		&cli.StringFlag{Name: "saslpass", Usage: "password for SASL plain", Sources: src("saslpass", "METALD_SASLPASS")},
		&cli.StringFlag{Name: "serverpass", Usage: "server password (sent via PASS before NICK/USER)", Sources: src("serverpass", "METALD_SERVERPASS")},

		// Bot Configuration
		&cli.StringSliceFlag{Name: "admins", Aliases: []string{"A"}, Usage: "comma-separated list of allowed hostmasks to administrate the bot", Sources: src("admins", "METALD_ADMINS")},
		&cli.BoolFlag{Name: "verbose", Aliases: []string{"V"}, Usage: "enable verbose logging (shortcut for --loglevel=debug)", Sources: src("verbose", "METALD_VERBOSE")},
		&cli.StringFlag{Name: "loglevel", Value: "info", Usage: "log level: debug, info, warn, error", Sources: src("loglevel", "METALD_LOGLEVEL")},
		&cli.StringFlag{Name: "logformat", Value: "text", Usage: "log format: text (colorized), json", Sources: src("logformat", "METALD_LOGFORMAT")},

		// API Configuration
		&cli.StringFlag{Name: "openaikey", Usage: "OpenAI API key", Sources: src("openaikey", "METALD_OPENAIKEY")},
		&cli.StringFlag{Name: "openaiurl", Usage: "OpenAI API URL (for custom endpoints)", Sources: src("openaiurl", "METALD_OPENAIURL")},
		&cli.StringFlag{Name: "anthropickey", Usage: "Anthropic API key", Sources: src("anthropickey", "METALD_ANTHROPICKEY")},
		&cli.StringFlag{Name: "geminikey", Usage: "Google Gemini API key", Sources: src("geminikey", "METALD_GEMINIKEY")},
		&cli.StringFlag{Name: "ollamaurl", Value: "http://localhost:11434", Usage: "Ollama API URL", Sources: src("ollamaurl", "METALD_OLLAMAURL")},
		&cli.StringFlag{Name: "ollamakey", Usage: "Ollama API key (Bearer token for authentication)", Sources: src("ollamakey", "METALD_OLLAMAKEY")},
		&cli.IntFlag{Name: "maxtokens", Value: 16384, Usage: "maximum number of tokens to generate", Sources: src("maxtokens", "METALD_MAXTOKENS")},
		&cli.StringFlag{Name: "model", Value: "ollama/llama3.2", Usage: "model to be used for responses", Sources: src("model", "METALD_MODEL")},
		&cli.DurationFlag{Name: "apitimeout", Aliases: []string{"t"}, Value: time.Minute * 5, Usage: "timeout for each completion request", Sources: src("apitimeout", "METALD_APITIMEOUT")},
		&cli.FloatFlag{Name: "temperature", Value: 0.7, Usage: "temperature for the completion", Sources: src("temperature", "METALD_TEMPERATURE")},
		&cli.FloatFlag{Name: "top_p", Usage: "nucleus sampling, 0-1 (unset: the server's default)", Sources: src("top_p", "METALD_TOP_P")},
		&cli.FloatFlag{Name: "top_k", Usage: "sample from the k likeliest tokens, 0-1000 (unset: the server's default)", Sources: src("top_k", "METALD_TOP_K")},
		&cli.FloatFlag{Name: "min_p", Usage: "drop tokens below this share of the likeliest, 0-1 (unset: the server's default)", Sources: src("min_p", "METALD_MIN_P")},
		&cli.FloatFlag{Name: "presence_penalty", Usage: "penalise tokens already used, -2 to 2 (unset: the server's default)", Sources: src("presence_penalty", "METALD_PRESENCE_PENALTY")},
		&cli.FloatFlag{Name: "dry_multiplier", Usage: "llama.cpp DRY repetition penalty strength, 0-5, 0 = off; 0.8 is typical (unset: the server's default)", Sources: src("dry_multiplier", "METALD_DRY_MULTIPLIER")},
		&cli.FloatFlag{Name: "dry_base", Usage: "DRY penalty growth per extra repeated token, 1-4 (unset: the server's default)", Sources: src("dry_base", "METALD_DRY_BASE")},
		&cli.FloatFlag{Name: "dry_allowed_length", Usage: "DRY: repeats up to this many tokens are free, 0-100 (unset: the server's default)", Sources: src("dry_allowed_length", "METALD_DRY_ALLOWED_LENGTH")},
		&cli.FloatFlag{Name: "dry_penalty_last_n", Usage: "DRY: how many recent tokens to scan, -1 = whole context (unset: the server's default)", Sources: src("dry_penalty_last_n", "METALD_DRY_PENALTY_LAST_N")},
		&cli.FloatFlag{Name: "repeat_penalty", Usage: "llama.cpp repetition penalty, 0-2, 1 = off (unset: the server's default)", Sources: src("repeat_penalty", "METALD_REPEAT_PENALTY")},
		&cli.StringFlag{Name: "thinkingeffort", Value: "off", Usage: "thinking effort level: off, low, medium, high", Sources: src("thinkingeffort", "METALD_THINKINGEFFORT")},
		&cli.BoolFlag{Name: "stream", Value: true, Usage: "enable streaming responses", Sources: src("stream", "METALD_STREAM")},
		&cli.StringSliceFlag{Name: "tool", Usage: "tools to load (shell scripts, MCP server JSON files, or native tools like irc__op)", Sources: src("tool", "METALD_TOOL")},
		&cli.StringSliceFlag{Name: "admintools", Usage: "namespaced tool name(s) restricted to admins (e.g. 'websearch__web_search')", Sources: src("admintools", "METALD_ADMINTOOLS")},
		&cli.BoolFlag{Name: "showthinkingaction", Value: true, Usage: "show '[thinking]' IRC action when bot is reasoning", Sources: src("showthinkingaction", "METALD_SHOWTHINKINGACTION")},
		&cli.BoolFlag{Name: "showtoolactions", Value: true, Usage: "show '[calling toolname]' IRC actions when executing tools", Sources: src("showtoolactions", "METALD_SHOWTOOLACTIONS")},
		&cli.BoolFlag{Name: "urlwatcher", Usage: "enable passive URL watching and analysis", Sources: src("urlwatcher", "METALD_URLWATCHER")},
		&cli.BoolFlag{Name: "urlwatchersilent", Usage: "run URL watcher without sending a reply in chat; response is discarded", Sources: src("urlwatchersilent", "METALD_URLWATCHERSILENT")},
		&cli.BoolFlag{Name: "sandbox", Usage: "run shell/bash/MCP tools inside a platform sandbox (macOS sandbox-exec, Linux bubblewrap)", Sources: src("sandbox", "METALD_SANDBOX")},
		&cli.BoolFlag{Name: "consoleonly", Usage: "start the console without joining IRC (maintenance)", Sources: src("consoleonly", "METALD_CONSOLEONLY")},
		&cli.BoolFlag{Name: "ignoreprivate", Usage: "ignore direct/private messages entirely (no response, no commands)", Sources: src("ignoreprivate", "METALD_IGNOREPRIVATE")},
		&cli.StringSliceFlag{Name: "botprefixes", Usage: "line prefixes that mark other bots' messages (e.g. '[metalai]')", Sources: src("botprefixes", "METALD_BOTPREFIXES")},
		&cli.StringSliceFlag{Name: "botnicks", Usage: "nicks of bots that have their own account; all their lines count as bot lines", Sources: src("botnicks", "METALD_BOTNICKS")},
		&cli.IntFlag{Name: "botreplylimit", Value: 5, Usage: "replies to other bots allowed in a row per channel before waiting for a human (0 = never reply to bots)", Sources: src("botreplylimit", "METALD_BOTREPLYLIMIT")},
		&cli.DurationFlag{Name: "botcooldown", Value: 10 * time.Minute, Usage: "quiet time after which the bot reply count resets", Sources: src("botcooldown", "METALD_BOTCOOLDOWN")},
		&cli.BoolFlag{Name: "commandsneedname", Value: true, Usage: "commands only work when addressed by name, e.g. 'Mizira +help'", Sources: src("commandsneedname", "METALD_COMMANDSNEEDNAME")},
		&cli.IntFlag{Name: "maxreplylines", Value: 4, Usage: "most IRC lines one reply may post; the rest is dropped (0 = no limit)", Sources: src("maxreplylines", "METALD_MAXREPLYLINES")},
		&cli.StringFlag{Name: "logfile", Value: "logs/mizira.log", Usage: "also write logs as JSON to this file (relative to datadir; \"off\" to disable)", Sources: src("logfile", "METALD_LOGFILE")},
		&cli.IntFlag{Name: "logmaxsize", Value: 10, Usage: "rotate the log file when it reaches this many MB", Sources: src("logmaxsize", "METALD_LOGMAXSIZE")},
		&cli.IntFlag{Name: "logkeep", Value: 5, Usage: "how many rotated log files to keep", Sources: src("logkeep", "METALD_LOGKEEP")},
		&cli.BoolFlag{Name: "partunlisted", Usage: "leave (PART) any channel other than the configured one, once per connection; the bot is silent there either way", Sources: src("partunlisted", "METALD_PARTUNLISTED")},
		&cli.IntFlag{Name: "floodmessages", Value: 5, Usage: "messages from one nick within floodwindow that trigger an auto-timeout (0 disables)", Sources: src("floodmessages", "METALD_FLOODMESSAGES")},
		&cli.BoolFlag{Name: "screenall", Usage: "screen every non-admin's messages and the replies to them, not just screennicks/filternicks", Sources: src("screenall", "METALD_SCREENALL")},
		&cli.StringSliceFlag{Name: "screennicks", Usage: "nicks whose messages are screened by a classifier before answering (empty disables)", Sources: src("screennicks", "METALD_SCREENNICKS")},
		&cli.StringFlag{Name: "screenrefusal", Value: "no.", Usage: "what to say when a screened message is refused", Sources: src("screenrefusal", "METALD_SCREENREFUSAL")},
		&cli.StringFlag{Name: "selfharmreply", Usage: "said instead of screenrefusal when a refused message talks about suicide or self-harm (empty = screenrefusal)", Sources: src("selfharmreply", "METALD_SELFHARMREPLY")},
		&cli.StringFlag{Name: "ignorenotice", Usage: "posted when screening ignores someone for harassment; {nick}, {minutes} and {reason} are filled in (empty = ignore quietly)", Sources: src("ignorenotice", "METALD_IGNORENOTICE")},
		&cli.StringSliceFlag{Name: "filternicks", Usage: "nicks whose conversations also get the bot's OUTGOING replies screened before posting (empty disables)", Sources: src("filternicks", "METALD_FILTERNICKS")},
		&cli.BoolFlag{Name: "promptfloor", Value: true, Usage: "prepend the operator's rules to any user-set +prompt persona (disable only for testing)", Sources: src("promptfloor", "METALD_PROMPTFLOOR")},
		// No defaults: the shipped text is in examples/chatbot.yml and the bot
		// refuses to start if any of these is empty.
		&cli.IntFlag{Name: "maxconcurrent", Value: 3, Usage: "requests handled at once across all networks (1 = strictly one at a time)", Sources: src("maxconcurrent", "METALD_MAXCONCURRENT")},
		&cli.StringFlag{Name: "adminlisten", Usage: "address for the operator page, e.g. 127.0.0.1:8766 (empty = off)", Sources: src("adminlisten", "METALD_ADMINLISTEN")},
		&cli.StringFlag{Name: "admintoken", Usage: "bearer token the operator page requires (empty = page off)", Sources: src("admintoken", "METALD_ADMINTOKEN")},
		&cli.StringFlag{Name: "statustoken", Usage: "bearer token for the operator page's read-only status bridge only (empty = admintoken only)", Sources: src("statustoken", "METALD_STATUSTOKEN")},
		&cli.StringSliceFlag{Name: "admintrustedproxies", Usage: "auth proxy addresses or ranges whose user header the operator page believes", Sources: src("admintrustedproxies", "METALD_ADMINTRUSTEDPROXIES")},
		&cli.StringSliceFlag{Name: "adminusers", Usage: "users the auth proxy may sign in to the operator page (empty = none)", Sources: src("adminusers", "METALD_ADMINUSERS")},
		&cli.StringSliceFlag{Name: "adminhosts", Usage: "names the operator page is opened under through the auth proxy", Sources: src("adminhosts", "METALD_ADMINHOSTS")},
		&cli.StringFlag{Name: "adminuserheader", Value: "X-Authentik-Username", Usage: "request header carrying the auth proxy's signed-in user", Sources: src("adminuserheader", "METALD_ADMINUSERHEADER")},
		&cli.StringFlag{Name: "commandprefix", Value: "+", Usage: "what starts a command, e.g. + or ! (punctuation only)", Sources: src("commandprefix", "METALD_COMMANDPREFIX")},
		&cli.StringFlag{Name: "pluginlib", Value: "plugins/lib", Usage: "shared Python library for tools, added to PYTHONPATH", Sources: src("pluginlib", "METALD_PLUGINLIB")},
		&cli.StringFlag{Name: "datadir", Value: ".", Usage: "directory for runtime state (memories, reminders, ignores, overrides)", Sources: src("datadir", "METALD_DATADIR")},
		&cli.StringFlag{Name: "floorprompt", Usage: "text prepended to a user-set +prompt persona when promptfloor is on (required)", Sources: src("floorprompt", "METALD_FLOORPROMPT")},
		&cli.StringFlag{Name: "gatekeeperpreamble", Usage: "system preamble for the inbound message classifier (required)", Sources: src("gatekeeperpreamble", "METALD_GATEKEEPERPREAMBLE")},
		&cli.StringFlag{Name: "gatekeeperpolicy", Usage: "policy the inbound message classifier enforces for screened nicks (required)", Sources: src("gatekeeperpolicy", "METALD_GATEKEEPERPOLICY")},
		&cli.StringFlag{Name: "classifypreamble", Usage: "system preamble shared by the tool and memory classifiers (required)", Sources: src("classifypreamble", "METALD_CLASSIFYPREAMBLE")},
		&cli.StringFlag{Name: "replyscreenpolicy", Usage: "policy the outbound reply classifier enforces for filtered nicks (required)", Sources: src("replyscreenpolicy", "METALD_REPLYSCREENPOLICY")},
		&cli.StringFlag{Name: "claimnudge", Usage: "sent to the model when its reply claims an action it never took; {action} is replaced (required)", Sources: src("claimnudge", "METALD_CLAIMNUDGE")},
		&cli.StringFlag{Name: "quotedpolicy", Usage: "policy for channel lines the bot reads as background (backlog, history search) under screenall (required)", Sources: src("quotedpolicy", "METALD_QUOTEDPOLICY")},
		&cli.BoolFlag{Name: "selfnotes", Value: true, Usage: "when channel chat is folded into the recap, ask the model for notes about the bot itself, for an admin to approve", Sources: src("selfnotes", "METALD_SELFNOTES")},
		&cli.StringFlag{Name: "compactprompt", Usage: "asks the model to merge one subject's memories into a shorter list, which the operator reviews before it replaces them; {subject} is replaced (required)", Sources: src("compactprompt", "METALD_COMPACTPROMPT")},
		&cli.StringFlag{Name: "peoplenoteprompt", Usage: "asks the model for facts about the people who spoke in chat being folded into the recap, for an admin to approve; {name} is replaced (required)", Sources: src("peoplenoteprompt", "METALD_PEOPLENOTEPROMPT")},
		&cli.StringFlag{Name: "selfnoteprompt", Usage: "asks the model for notes about the bot itself from chat being folded into the recap, for an admin to approve; {name} is replaced (required)", Sources: src("selfnoteprompt", "METALD_SELFNOTEPROMPT")},
		&cli.StringFlag{Name: "roommemoryframe", Usage: "text introducing room memory: facts about the channel and about the bot; {channel} is replaced (required)", Sources: src("roommemoryframe", "METALD_ROOMMEMORYFRAME")},
		&cli.IntFlag{Name: "roommemorylimit", Value: 15, Usage: "room facts (about the channel and the bot, admin-written) sent with each request", Sources: src("roommemorylimit", "METALD_ROOMMEMORYLIMIT")},
		&cli.IntFlag{Name: "memorypersubject", Value: 40, Usage: "memories one person or thing may hold; a save past it is refused (0 = no cap)", Sources: src("memorypersubject", "METALD_MEMORYPERSUBJECT")},
		&cli.IntFlag{Name: "lorefadedays", Value: 45, Usage: "days a lore memory (jokes, events) may go unmentioned before she stops bringing it up unasked; it comes back when it is mentioned (0 = never fade)", Sources: src("lorefadedays", "METALD_LOREFADEDAYS")},
		&cli.StringFlag{Name: "lookmergeprompt", Usage: "merges a newly saved avatar look into the one already held, so each person keeps one current look; {subject} is replaced (required)", Sources: src("lookmergeprompt", "METALD_LOOKMERGEPROMPT")},
		&cli.StringFlag{Name: "sortprompt", Usage: "suggests a kind, the person and the others involved for memories saved without a kind; the operator reviews each suggestion before it is applied (required)", Sources: src("sortprompt", "METALD_SORTPROMPT")},
		&cli.StringFlag{Name: "presenceframe", Usage: "heads the list of who is in the channel now, which goes with a message when it has changed (required)", Sources: src("presenceframe", "METALD_PRESENCEFRAME")},
		&cli.StringFlag{Name: "timeframe", Usage: "heads the current time (UTC, and the local time of the speaker and anyone named who has a time zone), sent with each message (required)", Sources: src("timeframe", "METALD_TIMEFRAME")},
		&cli.StringFlag{Name: "memoryframe", Usage: "text introducing what the bot remembers about the speaker; {nick} is replaced (required)", Sources: src("memoryframe", "METALD_MEMORYFRAME")},
		&cli.StringFlag{Name: "memorypolicy", Usage: "policy checked before a fact is written to memory (required)", Sources: src("memorypolicy", "METALD_MEMORYPOLICY")},
		&cli.StringFlag{Name: "recapprompt", Usage: "instructions for folding older conversation into the channel recap (required)", Sources: src("recapprompt", "METALD_RECAPPROMPT")},
		&cli.StringFlag{Name: "recapframe", Usage: "text introducing the channel recap to the model (required)", Sources: src("recapframe", "METALD_RECAPFRAME")},
		&cli.StringFlag{Name: "backlogframe", Usage: "text introducing recent channel lines the bot was not addressed in (required)", Sources: src("backlogframe", "METALD_BACKLOGFRAME")},
		&cli.StringFlag{Name: "taskprompt", Usage: "added to the system prompt when the bot works on a background task (required)", Sources: src("taskprompt", "METALD_TASKPROMPT")},
		&cli.StringFlag{Name: "goalprompt", Usage: "first round of a goal; {objective}, {criteria}, {rounds} are replaced (required)", Sources: src("goalprompt", "METALD_GOALPROMPT")},
		&cli.StringFlag{Name: "goalroundprompt", Usage: "later rounds of a goal; {round}, {rounds}, {feedback}, {todo}, {notes} are replaced (required)", Sources: src("goalroundprompt", "METALD_GOALROUNDPROMPT")},
		&cli.StringFlag{Name: "delegateprompt", Usage: "added to the system prompt of a helper background work delegates a sub-question to (required)", Sources: src("delegateprompt", "METALD_DELEGATEPROMPT")},
		&cli.StringFlag{Name: "goalverifyprompt", Usage: "instructions for the reviewer that decides whether a goal is done (required)", Sources: src("goalverifyprompt", "METALD_GOALVERIFYPROMPT")},
		&cli.StringFlag{Name: "emptyreplynote", Usage: "sent to the model once when it finishes without writing a reply (required)", Sources: src("emptyreplynote", "METALD_EMPTYREPLYNOTE")},
		&cli.StringFlag{Name: "toolretrynote", Usage: "sent to the model after it writes a tool call as text; {tools} is replaced by the exact tool names (required)", Sources: src("toolretrynote", "METALD_TOOLRETRYNOTE")},
		&cli.StringFlag{Name: "relevantframe", Usage: "text introducing remembered facts related to the message (required)", Sources: src("relevantframe", "METALD_RELEVANTFRAME")},
		&cli.DurationFlag{Name: "floodwindow", Value: 30 * time.Second, Usage: "sliding window for flood detection", Sources: src("floodwindow", "METALD_FLOODWINDOW")},
		&cli.DurationFlag{Name: "floodtimeout", Value: 5 * time.Minute, Usage: "how long a flooding nick is auto-ignored", Sources: src("floodtimeout", "METALD_FLOODTIMEOUT")},

		// Timeouts and Behavior
		&cli.BoolFlag{Name: "addressed", Aliases: []string{"a"}, Value: true, Usage: "require bot be addressed by nick for response", Sources: src("addressed", "METALD_ADDRESSED")},
		&cli.StringFlag{Name: "trigger", Usage: "word/phrase that activates the bot instead of its nick (default: bot's nick)", Sources: src("trigger", "METALD_TRIGGER")},
		&cli.StringFlag{Name: "responseprefix", Usage: "prefix prepended to every response line (e.g. '[metalai]')", Sources: src("responseprefix", "METALD_RESPONSEPREFIX")},
		&cli.DurationFlag{Name: "sessionduration", Aliases: []string{"S"}, Value: time.Minute * 10, Usage: "after a conversation is idle this long, its older turns are folded into the channel recap", Sources: src("sessionduration", "METALD_SESSIONDURATION")},
		&cli.IntFlag{Name: "channelbacklog", Value: 30, Usage: "recent unaddressed channel lines included with the next request (0 = off)", Sources: src("channelbacklog", "METALD_CHANNELBACKLOG")},
		&cli.DurationFlag{Name: "channelbacklogwindow", Value: 20 * time.Minute, Usage: "how far back those channel lines may reach", Sources: src("channelbacklogwindow", "METALD_CHANNELBACKLOGWINDOW")},
		&cli.IntFlag{Name: "recapmax", Value: 6000, Usage: "character limit of a channel recap", Sources: src("recapmax", "METALD_RECAPMAX")},
		&cli.IntFlag{Name: "maxiterations", Value: 10, Usage: "model calls one request may make, tool rounds included", Sources: src("maxiterations", "METALD_MAXITERATIONS")},
		&cli.DurationFlag{Name: "taskmaxtime", Value: 30 * time.Minute, Usage: "wall clock for one background task", Sources: src("taskmaxtime", "METALD_TASKMAXTIME")},
		&cli.IntFlag{Name: "taskmaxtokens", Value: 65536, Usage: "output one model call in background work may produce, thinking included", Sources: src("taskmaxtokens", "METALD_TASKMAXTOKENS")},
		&cli.IntFlag{Name: "taskmaxiterations", Value: 30, Usage: "model calls one background task may make", Sources: src("taskmaxiterations", "METALD_TASKMAXITERATIONS")},
		&cli.IntFlag{Name: "taskdailylimit", Value: 3, Usage: "background tasks a non-admin may start per day (0 = only admins)", Sources: src("taskdailylimit", "METALD_TASKDAILYLIMIT")},
		&cli.IntFlag{Name: "taskmaxactive", Value: 1, Usage: "queued or running background tasks a non-admin may have at once", Sources: src("taskmaxactive", "METALD_TASKMAXACTIVE")},
		&cli.IntFlag{Name: "goalmaxruns", Value: 20, Usage: "rounds a goal may take", Sources: src("goalmaxruns", "METALD_GOALMAXRUNS")},
		&cli.DurationFlag{Name: "goalmaxtime", Value: 60 * time.Minute, Usage: "total time a goal's rounds may take", Sources: src("goalmaxtime", "METALD_GOALMAXTIME")},
		&cli.DurationFlag{Name: "goaldeadline", Value: 24 * time.Hour, Usage: "how long after it starts a goal must be done", Sources: src("goaldeadline", "METALD_GOALDEADLINE")},
		&cli.DurationFlag{Name: "goalupdateinterval", Value: 5 * time.Minute, Usage: "least time between a goal's progress lines", Sources: src("goalupdateinterval", "METALD_GOALUPDATEINTERVAL")},
		&cli.IntFlag{Name: "historydays", Value: 30, Usage: "days of chat kept searchable by history__search (0 = keep no chat log)", Sources: src("historydays", "METALD_HISTORYDAYS")},
		&cli.IntFlag{Name: "maxcontext", Value: 0, Usage: "maximum token count for session history (0 = unlimited)", Sources: src("maxcontext", "METALD_MAXCONTEXT")},
		&cli.IntFlag{Name: "chunkmax", Aliases: []string{"m"}, Value: 350, Usage: "maximum number of characters to send as a single message", Sources: src("chunkmax", "METALD_CHUNKMAX")},

		// Personality / Prompting
		&cli.StringFlag{Name: "greeting", Value: "hello.", Usage: "prompt to be used when the bot joins the channel", Sources: src("greeting", "METALD_GREETING")},
		&cli.BoolFlag{Name: "opwatcher", Usage: "enable +o watcher to trigger LLM on being opped", Sources: src("opwatcher", "METALD_OPWATCHER")},
		&cli.StringFlag{Name: "opwatchertemplate", Value: "you were just %s by %s", Usage: "prompt template: first %s=action (opped/deopped), second %s=nick", Sources: src("opwatchertemplate", "METALD_OPWATCHERTEMPLATE")},
		&cli.StringFlag{Name: "prompt", Value: "you are a helpful chatbot. do not use caps. do not use emoji.", Usage: "initial system prompt", Sources: src("prompt", "METALD_PROMPT")},
	}
}

func getConfigPath() string {
	// Check env first
	if v := os.Getenv("METALD_CONFIG"); v != "" {
		return v
	}
	// Check args
	for i, arg := range os.Args {
		if arg == "--config" || arg == "-b" {
			if i+1 < len(os.Args) {
				return os.Args[i+1]
			}
		}
		if strings.HasPrefix(arg, "--config=") {
			return strings.TrimPrefix(arg, "--config=")
		}
		// Handle -b=... if needed, though standard is space
	}
	return ""
}

func (c *Configuration) PrintConfig() {
	mask := func(key string) string {
		if key == "" || len(key) <= 3 {
			return key
		}
		return strings.Repeat("*", len(key)-3) + key[len(key)-3:]
	}

	fields := []struct{ name, value string }{
		{"nick", c.Server.Nick},
		{"server", c.Server.Server},
		{"port", fmt.Sprintf("%d", c.Server.Port)},
		{"channel", c.Server.Channel},
		{"channelkey", mask(c.Server.ChannelKey)},
		{"tls", fmt.Sprintf("%t", c.Server.SSL)},
		{"tlsinsecure", fmt.Sprintf("%t", c.Server.TLSInsecure)},
		{"saslnick", c.Server.SASLNick},
		{"saslpass", mask(c.Server.SASLPass)},
		{"serverpass", mask(c.Server.ServerPass)},
		{"admins", fmt.Sprintf("%v", List(&c.Bot.Admins))},
		{"verbose", fmt.Sprintf("%t", c.Bot.Verbose)},
		{"addressed", fmt.Sprintf("%t", c.Bot.Addressed)},
		{"trigger", c.Bot.Trigger},
		{"responseprefix", c.Bot.ResponsePrefix},
		{"chunkmax", fmt.Sprintf("%d", c.Session.ChunkMax)},
		{"clienttimeout", c.API.Timeout.String()},
		{"maxcontext", fmt.Sprintf("%d", c.Session.MaxContext)},
		{"maxtokens", fmt.Sprintf("%d", c.Model.MaxTokens)},
		{"tool", fmt.Sprintf("%v", List(&c.Bot.Tools))},
		{"admintools", fmt.Sprintf("%v", List(&c.Bot.AdminTools))},
		{"showthinkingaction", fmt.Sprintf("%t", c.Bot.ShowThinkingAction)},
		{"showtoolactions", fmt.Sprintf("%t", c.Bot.ShowToolActions)},
		{"urlwatcher", fmt.Sprintf("%t", c.Bot.URLWatcher)},
		{"urlwatchersilent", fmt.Sprintf("%t", c.Bot.URLWatcherSilent)},
		{"sandbox", fmt.Sprintf("%t", c.Bot.Sandbox)},
		{"ignoreprivate", fmt.Sprintf("%t", c.Bot.IgnorePrivate)},
		{"partunlisted", fmt.Sprintf("%t", c.Bot.PartUnlisted)},
		{"botprefixes", fmt.Sprintf("%v", List(&c.Bot.BotPrefixes))},
		{"botnicks", fmt.Sprintf("%v", List(&c.Bot.BotNicks))},
		{"botreplylimit", fmt.Sprintf("%d", c.Bot.BotReplyLimit)},
		{"botcooldown", c.Bot.BotCooldown.String()},
		{"commandsneedname", fmt.Sprintf("%t", c.Bot.CommandsNeedName)},
		{"maxreplylines", fmt.Sprintf("%d", c.Bot.MaxReplyLines)},
		{"lorefadedays", fmt.Sprintf("%d", c.Bot.LoreFadeDays)},
		{"logfile", c.Bot.LogFile},
		{"sessionduration", c.Session.TTL.String()},
		{"channelbacklog", fmt.Sprintf("%d", c.Session.Backlog)},
		{"channelbacklogwindow", c.Session.BacklogWindow.String()},
		{"recapmax", fmt.Sprintf("%d", c.Session.RecapMax)},
		{"historydays", fmt.Sprintf("%d", c.Session.HistoryDays)},
		{"maxiterations", fmt.Sprintf("%d", c.Session.MaxIterations)},
		{"taskmaxtime", c.Session.TaskMaxTime.String()},
		{"taskmaxiterations", fmt.Sprintf("%d", c.Session.TaskMaxIterations)},
		{"taskmaxtokens", fmt.Sprintf("%d", c.Session.TaskMaxTokens)},
		{"taskdailylimit", fmt.Sprintf("%d", c.Session.TaskDailyLimit)},
		{"taskmaxactive", fmt.Sprintf("%d", c.Session.TaskMaxActive)},
		{"goalmaxruns", fmt.Sprintf("%d", c.Session.GoalMaxRuns)},
		{"goalmaxtime", c.Session.GoalMaxTime.String()},
		{"goaldeadline", c.Session.GoalDeadline.String()},
		{"goalupdateinterval", c.Session.GoalUpdateInterval.String()},
		{"openaikey", mask(c.API.OpenAIKey)},
		{"anthropickey", mask(c.API.AnthropicKey)},
		{"geminikey", mask(c.API.GeminiKey)},
		{"openaiurl", c.API.OpenAIURL},
		{"ollamaurl", c.API.OllamaURL},
		{"model", c.Model.Model},
		{"temperature", fmt.Sprintf("%f", c.Model.Temperature)},
		{"sampling", FormatSampling(c.Model.Sampling)},
		{"thinkingeffort", c.Model.ThinkingEffort},
		{"stream", fmt.Sprintf("%t", c.Model.Stream)},
		{"prompt", c.Bot.Prompt},
		{"greeting", c.Bot.Greeting},
		{"opwatcher", fmt.Sprintf("%t", c.Bot.OpWatcher)},
		{"opwatchertemplate", c.Bot.OpWatcherTemplate},
	}

	for _, f := range fields {
		fmt.Printf("%s: %s\n", f.name, f.value)
	}
}

// EffectiveResponsePrefix is the prefix for replies on this network: the
// network's own override when it has one, otherwise the shared bot setting.
func (c *Configuration) EffectiveResponsePrefix() string {
	if c.Server != nil && c.Server.ResponsePrefix != nil {
		return *c.Server.ResponsePrefix
	}
	return c.Bot.ResponsePrefix
}

func NewConfiguration(c *cli.Command) *Configuration {
	if c.IsSet("config") {
		slog.Info("config_loaded", "path", c.String("config"))
	}

	config := &Configuration{
		Server: &ServerConfig{
			Nick:        c.String("nick"),
			Server:      c.String("server"),
			Port:        c.Int("port"),
			Channel:     c.String("channel"),
			ChannelKey:  c.String("channelkey"),
			SSL:         c.Bool("tls"),
			TLSInsecure: c.Bool("tlsinsecure"),
			SASLNick:    c.String("saslnick"),
			SASLPass:    c.String("saslpass"),
			ServerPass:  c.String("serverpass"),
		},
		Bot: &BotConfig{
			Admins:              c.StringSlice("admins"),
			Verbose:             c.Bool("verbose"),
			LogLevel:            c.String("loglevel"),
			LogFormat:           c.String("logformat"),
			Addressed:           c.Bool("addressed"),
			Trigger:             c.String("trigger"),
			ResponsePrefix:      c.String("responseprefix"),
			Prompt:              c.String("prompt"),
			Greeting:            c.String("greeting"),
			OpWatcher:           c.Bool("opwatcher"),
			OpWatcherTemplate:   c.String("opwatchertemplate"),
			Tools:               c.StringSlice("tool"),
			AdminTools:          c.StringSlice("admintools"),
			ShowThinkingAction:  c.Bool("showthinkingaction"),
			ShowToolActions:     c.Bool("showtoolactions"),
			URLWatcher:          c.Bool("urlwatcher"),
			URLWatcherSilent:    c.Bool("urlwatchersilent"),
			Sandbox:             c.Bool("sandbox"),
			IgnorePrivate:       c.Bool("ignoreprivate"),
			ConsoleOnly:         c.Bool("consoleonly"),
			PartUnlisted:        c.Bool("partunlisted"),
			BotPrefixes:         c.StringSlice("botprefixes"),
			BotNicks:            c.StringSlice("botnicks"),
			BotReplyLimit:       int(c.Int("botreplylimit")),
			BotCooldown:         c.Duration("botcooldown"),
			CommandsNeedName:    c.Bool("commandsneedname"),
			MaxReplyLines:       int(c.Int("maxreplylines")),
			LogFile:             c.String("logfile"),
			LogMaxSizeMB:        int(c.Int("logmaxsize")),
			LogKeep:             int(c.Int("logkeep")),
			FloodMessages:       c.Int("floodmessages"),
			ScreenNicks:         c.StringSlice("screennicks"),
			ScreenAll:           c.Bool("screenall"),
			ScreenRefusal:       c.String("screenrefusal"),
			SelfHarmReply:       c.String("selfharmreply"),
			IgnoreNotice:        c.String("ignorenotice"),
			FilterNicks:         c.StringSlice("filternicks"),
			PromptFloor:         c.Bool("promptfloor"),
			DataDir:             c.String("datadir"),
			MaxConcurrent:       int(c.Int("maxconcurrent")),
			AdminListen:         c.String("adminlisten"),
			AdminToken:          c.String("admintoken"),
			StatusToken:         c.String("statustoken"),
			AdminTrustedProxies: c.StringSlice("admintrustedproxies"),
			AdminUsers:          c.StringSlice("adminusers"),
			AdminHosts:          c.StringSlice("adminhosts"),
			AdminUserHeader:     c.String("adminuserheader"),
			PluginLib:           c.String("pluginlib"),
			CommandPrefix:       c.String("commandprefix"),
			FloorPrompt:         c.String("floorprompt"),
			GatekeeperPreamble:  c.String("gatekeeperpreamble"),
			GatekeeperPolicy:    c.String("gatekeeperpolicy"),
			ClassifyPreamble:    c.String("classifypreamble"),
			ReplyScreenPolicy:   c.String("replyscreenpolicy"),
			MemoryPolicy:        c.String("memorypolicy"),
			MemoryFrame:         c.String("memoryframe"),
			ClaimNudge:          c.String("claimnudge"),
			QuotedPolicy:        c.String("quotedpolicy"),
			RoomMemoryFrame:     c.String("roommemoryframe"),
			SelfNotePrompt:      c.String("selfnoteprompt"),
			PeopleNotePrompt:    c.String("peoplenoteprompt"),
			SelfNotes:           c.Bool("selfnotes"),
			CompactPrompt:       c.String("compactprompt"),
			RoomMemoryLimit:     int(c.Int("roommemorylimit")),
			MemoryPerSubject:    int(c.Int("memorypersubject")),
			LoreFadeDays:        int(c.Int("lorefadedays")),
			LookMergePrompt:     c.String("lookmergeprompt"),
			SortPrompt:          c.String("sortprompt"),
			PresenceFrame:       c.String("presenceframe"),
			TimeFrame:           c.String("timeframe"),
			RecapPrompt:         c.String("recapprompt"),
			RecapFrame:          c.String("recapframe"),
			BacklogFrame:        c.String("backlogframe"),
			RelevantFrame:       c.String("relevantframe"),
			ToolRetryNote:       c.String("toolretrynote"),
			EmptyReplyNote:      c.String("emptyreplynote"),
			TaskPrompt:          c.String("taskprompt"),
			GoalPrompt:          c.String("goalprompt"),
			GoalRoundPrompt:     c.String("goalroundprompt"),
			GoalVerifyPrompt:    c.String("goalverifyprompt"),
			DelegatePrompt:      c.String("delegateprompt"),
			FloodWindow:         c.Duration("floodwindow"),
			FloodTimeout:        c.Duration("floodtimeout"),
		},
		Model: &ModelConfig{
			Model:          c.String("model"),
			MaxTokens:      c.Int("maxtokens"),
			Temperature:    float32(c.Float("temperature")),
			Sampling:       readSampling(c),
			ThinkingEffort: c.String("thinkingeffort"),
			Stream:         c.Bool("stream"),
		},

		Session: &SessionConfig{
			ChunkMax:      c.Int("chunkmax"),
			MaxContext:    c.Int("maxcontext"),
			TTL:           c.Duration("sessionduration"),
			Backlog:       c.Int("channelbacklog"),
			BacklogWindow: c.Duration("channelbacklogwindow"),
			RecapMax:      c.Int("recapmax"),
			HistoryDays:   c.Int("historydays"),
			MaxIterations: c.Int("maxiterations"),

			TaskMaxTime:       c.Duration("taskmaxtime"),
			TaskMaxIterations: c.Int("taskmaxiterations"),
			TaskMaxTokens:     c.Int("taskmaxtokens"),
			TaskDailyLimit:    c.Int("taskdailylimit"),
			TaskMaxActive:     c.Int("taskmaxactive"),

			GoalMaxRuns:        c.Int("goalmaxruns"),
			GoalMaxTime:        c.Duration("goalmaxtime"),
			GoalDeadline:       c.Duration("goaldeadline"),
			GoalUpdateInterval: c.Duration("goalupdateinterval"),
		},

		API: &APIConfig{
			Timeout:      c.Duration("apitimeout"),
			OpenAIKey:    c.String("openaikey"),
			OpenAIURL:    c.String("openaiurl"),
			AnthropicKey: c.String("anthropickey"),
			GeminiKey:    c.String("geminikey"),
			OllamaURL:    c.String("ollamaurl"),
			OllamaKey:    c.String("ollamakey"),
		},
	}

	// Every model-facing prompt must be configured. Starting with an empty
	// classifier policy would silently screen nothing, so refuse instead.
	if missing := MissingPrompts(config.Bot); len(missing) > 0 {
		slog.Error("prompts_missing",
			"keys", strings.Join(missing, ", "),
			"hint", "copy them from examples/chatbot.yml")
		os.Exit(1)
	}

	for key, v := range config.Model.Sampling {
		if err := CheckSampling(key, v); err != nil {
			slog.Error("sampling_invalid", "error", err.Error())
			os.Exit(1)
		}
	}

	nets, err := parseNetworks(getConfigPath(), config.Server)
	if err != nil {
		slog.Error("networks_config_invalid", "error", err.Error())
		os.Exit(1)
	}
	if len(nets) == 0 {
		config.Networks = []*ServerConfig{config.Server}
	} else {
		config.Networks = nets
		// The first network becomes the process default, so anything still
		// reading cfg.Server (startup logging, reminders) behaves sanely.
		config.Server = nets[0]
		slog.Info("networks_configured", "count", len(nets))
	}

	// A15: refuse rather than send a password where it can be read or intercepted.
	if insecure := InsecureCredentialNetworks(config.Networks); len(insecure) > 0 {
		slog.Error("credentials_require_tls",
			"networks", strings.Join(insecure, ", "),
			"hint", "set tls: true and tlsinsecure: false, or remove serverpass/saslpass")
		os.Exit(1)
	}

	return config
}

// readSampling collects the sampling settings that config, flags or environment actually set.
func readSampling(c *cli.Command) map[string]float64 {
	out := map[string]float64{}
	for _, key := range SamplingKeys {
		if c.IsSet(key) {
			out[key] = c.Float(key)
		}
	}
	return out
}
