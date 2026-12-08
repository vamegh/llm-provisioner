# Records docs/images/models-menu.gif: the models menu, browsing only (nothing is applied).
# Run from the repo root: vhs docs/tapes/models.tape
# BOX: ssh options and destination of a server with llm-provision installed and docs/tapes/demo.sh copied to
# ~/llm-provision-demo/demo.sh. Example: export BOX="user@server"
Output docs/images/models-menu.gif
Set Shell zsh
Set FontSize 13
Set Width 1700
Set Height 980
Set Padding 10
Set TypingSpeed 40ms
Set Theme "Builtin Dark"

Hide
Type 'clear; ssh -t ${=BOX} llm-provision-demo/demo.sh models'
Enter
Sleep 6s
Show

Sleep 2s
Down Sleep 700ms
Down Sleep 700ms
Down Sleep 1s
# fields of the row: the help panel follows
Right Sleep 1.2s
Right Sleep 1.2s
Right Sleep 1.2s
Right Sleep 1.2s
Right Sleep 1.2s
Right Sleep 1.2s
Right Sleep 2.5s
# the RANK field: this model's eval details
Right Sleep 5s
Up Sleep 4s
Up Sleep 4s
# sort by rank
Type "s" Sleep 1s
Type "s" Sleep 2.5s
# search
Type "/" Sleep 500ms
Type "qwen" Sleep 2s
Escape Sleep 1s
# eval screen and perplexity screen
Type "e" Sleep 4s
Escape Sleep 1s
Type "p" Sleep 4s
Escape Sleep 1s
# filter
Type "f" Sleep 3s
Escape Sleep 1s
Type "q"
Sleep 1s
