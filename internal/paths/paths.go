// Package paths lists the fixed file and directory locations used by several packages.
package paths

const (
	HardenDir  = "/etc/llm-provisioner"
	FWFile     = HardenDir + "/firewall.nft"
	FWUnit     = "/etc/systemd/system/llm-provisioner-firewall.service"
	FWTable    = "llm_provisioner"
	SSHDDropin = "/etc/ssh/sshd_config.d/00-llm-provisioner.conf"
)

const (
	LemonadeState   = "/var/lib/lemonade"
	LemonadeConfig  = LemonadeState + "/config.json"
	LemonadeRecipes = LemonadeState + "/recipe_options.json"
	LemonadeEnv     = "/etc/default/lemond"
	LlamaLink       = "/opt/llama.cpp" // symlink to the active /opt/llama.cpp-<tag>
	GPUOrderEnv     = "/run/llm-provisioner/gpu-order.env"
)

// ExtraRoot holds the ComfyUI model folders (not the Lemonade models: those live in <disk>/models, see StateDir).
const ExtraRoot = "/var/cache/models"

const (
	StateDir  = "/var/lib/llm-provision"
	StateFile = StateDir + "/state.json" // written by the tool only (not a setting)
	ModelsDir = StateDir + "/models"     // models on the system disk
	EvalDir   = StateDir + "/eval"       // llm-provision eval: one JSON file per model and run, test data
	// EvalProgress is written while llm-provision eval runs: its process id, then what it is doing (the models
	// menu shows it).
	EvalProgress = EvalDir + "/progress"
	// ApplyMark is written while models --apply runs (its process id): llm-helper loads no model until it is gone, so
	// Lemonade is not busy loading the default model while apply registers models and routers.
	ApplyMark = "/run/llm-provision-models-apply"
	// HelperBusy is written while llm-helper loads models (its process id): a test that starts then waits until it
	// is gone, so the helper's loads do not land in the test (models.WaitHelperIdle).
	HelperBusy = "/run/llm-provision-helper-busy"
	BinPath    = "/usr/local/sbin/llm-provision"
	ConfigFile = "/etc/llm-provision/config.yaml"
	LogPath    = "/var/log/llm-provisioner.log"
)
