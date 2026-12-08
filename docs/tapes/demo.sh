#!/bin/sh
# Copy to ~/llm-provision-demo/demo.sh on the server, next to the llm-provision binary to record (llm-provision-public).
# Runs a menu (setup or models) with the demo hostname "anvil", for the README recordings. Browse only.
cd ~/llm-provision-demo && exec sudo -n unshare --uts sh -c "hostname anvil; exec ./llm-provision-public $1"
