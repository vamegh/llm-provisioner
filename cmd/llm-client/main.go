// Command llm-client installs OpenCode on a laptop or desktop (macOS or Linux) and configures it for an
// llm-provision server. It only touches the user's own files; it has no server code.
package main

import (
	"fmt"
	"os"
	"strings"

	"llm-provisioner/internal/client"
	"llm-provisioner/internal/sys"
)

func usage() {
	fmt.Printf(`llm-client %s - set up OpenCode for an llm-provision server (macOS or Linux, run as your normal user)

Usage: llm-client --url http://<server>:13305 [flags]

It asks the Lemonade server which models are installed and writes OpenCode's configuration for them.

  --url URL         Lemonade address, for example http://192.168.1.50:13305 (the /api/v1 part is added)
  --api-key KEY     Lemonade API key (asked if not given; stored in the OpenCode config, mode 600; "none" = no key)
  --default MODEL   default model id (default: the server's default model, set in its models menu with m;
                    else the first installed model that is not uncensored)
  --no-install      only write the configuration, do not install OpenCode
  --dry-run         show what would be done, change nothing
  -h, --help        this help        --version   print the version
`, sys.Version)
}

func main() {
	sys.InitColors()
	o := &client.Options{}
	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		a, v, hasV := args[i], "", false
		if strings.HasPrefix(a, "--") && strings.Contains(a, "=") {
			p := strings.SplitN(a, "=", 2)
			a, v, hasV = p[0], p[1], true
		}
		need := func() string {
			if hasV {
				return v
			}
			if i+1 >= len(args) {
				sys.Die("flag %s needs a value", a)
			}
			i++
			return args[i]
		}
		switch a {
		case "-h", "--help", "help":
			usage()
			return
		case "--version", "version":
			fmt.Println("llm-client", sys.Version)
			return
		case "--api-key":
			o.APIKey = need()
		case "--url":
			o.URL = need()
		case "--default":
			o.Default = need()
		case "--no-install":
			o.NoInstall = true
		case "--dry-run":
			o.DryRun = true
		default:
			sys.Errl("unknown argument: %s", a)
			usage()
			os.Exit(2)
		}
	}
	sys.SetMode(o.DryRun, false)
	client.Run(o)
}
