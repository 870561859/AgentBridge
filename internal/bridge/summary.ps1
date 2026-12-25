# Inspect syntax only. Do not evaluate expressions, expand variables,
# resolve aliases, or copy argument text into the audit stream.
& {
    $items = @()
    try {
        $nodes = $block.Ast.FindAll({
            param($node)
            $node -is [System.Management.Automation.Language.CommandAst] -or
                $node -is [System.Management.Automation.Language.InvokeMemberExpressionAst]
        }, $true)
        foreach ($node in $nodes) {
            if ($items.Count -ge 12) {
                $items += '...'
                break
            }
            if ($node -is [System.Management.Automation.Language.CommandAst]) {
                $name = $node.GetCommandName()
                if ($name -cnotmatch '^[A-Za-z][A-Za-z0-9_.-]{0,47}$') {
                    $items += 'dynamic'
                    continue
                }
                $line = $name
                $elements = $node.CommandElements
                for ($i = 1; $i -lt $elements.Count; $i++) {
                    if ($line.Length -ge 72) { $line += ' ...'; break }
                    $part = $elements[$i]
                    if ($part -is [System.Management.Automation.Language.CommandParameterAst] -and
                        $part.ParameterName -cmatch '^[A-Za-z][A-Za-z0-9-]{0,31}$') {
                        $line += ' -' + $part.ParameterName
                        if ($null -ne $part.Argument) { $line += ' ...' }
                    } elseif ($i -eq 1 -and $name -match '^(git|go|npm|dotnet)(\.exe)?$' -and
                        $part -is [System.Management.Automation.Language.StringConstantExpressionAst] -and
                        $part.Value -cmatch '^(status|diff|log|branch|fetch|pull|push|build|test|run|version|install|list|vet|mod|restore|publish)$') {
                        $line += ' ' + $part.Value
                    } elseif (!$line.EndsWith(' ...')) {
                        $line += ' ...'
                    }
                }
                $items += $line
            } elseif ($node.Member -is [System.Management.Automation.Language.StringConstantExpressionAst] -and
                      $node.Member.Value -cmatch '^[A-Za-z][A-Za-z0-9_]{0,47}$') {
                $items += 'method: ' + $node.Member.Value
            }
        }
    } catch {
        $items = @()
    }
    [Console]::Out.Write(($items -join '|') + [char]10)
}
