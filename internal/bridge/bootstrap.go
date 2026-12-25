package bridge

import _ "embed"

// The marker precedes user output. The optional metadata is generated
// from the parsed syntax tree, never by evaluating argument expressions.
//
//go:embed summary.ps1
var summaryScript string

func bootstrap(withSummary bool) string {
	const init = `$ErrorActionPreference='Stop'
$utf8=New-Object System.Text.UTF8Encoding($false)
[Console]::InputEncoding=$utf8
[Console]::OutputEncoding=$utf8
$OutputEncoding=$utf8
$source=[Console]::In.ReadToEnd()
$block=[scriptblock]::Create($source)
[Console]::Out.Write('AgentBridge-PS-1'+[char]10)
`
	const run = `[Console]::Out.Flush()
& $block
if (!$?) {exit 1}
if ($null -ne $LASTEXITCODE) {exit $LASTEXITCODE}
`
	if withSummary {
		return init + summaryScript + "\n" + run
	}
	return init + run
}
