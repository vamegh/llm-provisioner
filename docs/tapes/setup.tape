# Records docs/images/setup-menu.gif: the setup menu, browsing only (nothing is applied).
# Run from the repo root: vhs docs/tapes/setup.tape
# BOX: ssh options and destination of a server with llm-provision installed and docs/tapes/demo.sh copied to
# ~/llm-provision-demo/demo.sh. Example: export BOX="user@server"
Output docs/images/setup-menu.gif
Set Shell zsh
Set FontSize 13
Set Width 1700
Set Height 980
Set Padding 10
Set TypingSpeed 40ms
Set Theme "Builtin Dark"

Hide
Type 'clear; ssh -t ${=BOX} llm-provision-demo/demo.sh setup'
Enter
Sleep 8s
Show

Sleep 2s
# the sections, with their state
Down Sleep 1.2s
Down Sleep 1.2s
Down Sleep 1.2s
Down Sleep 1.2s
Down Sleep 1.2s
Down Sleep 1.2s
Down Sleep 1.5s
# GPU memory and kernel: its fields, help on the right
Type "2" Sleep 1s
Right Sleep 2.5s
Down Sleep 2.5s
Down Sleep 2.5s
Left Sleep 1s
# Lemonade and llama.cpp
Type "4" Sleep 1s
Right Sleep 2s
Down Sleep 1.5s
Down Sleep 1.5s
Down Sleep 2s
Left Sleep 1s
# Optional extras
Type "5" Sleep 1s
Right Sleep 2s
Down Sleep 1.5s
Down Sleep 1.5s
Down Sleep 1.5s
Down Sleep 1.5s
Down Sleep 2s
Left Sleep 1s
# the review of everything Apply would do
Type "9" Sleep 5s
Type "q"
Sleep 2s
