<#
.SYNOPSIS
    Read-only local Mivo Docker/PostgreSQL/Redis operational diagnostics tool.

.DESCRIPTION
    Inspects the local Mivo Docker Compose stack without performing any mutations.
    Supports container status, HTTP health probes (via curl.exe), Redis/Asynq queue
    depths (via REDISCLI_AUTH and SMEMBERS/LLEN/ZCARD, never KEYS *), PostgreSQL/ParadeDB
    document and Space statistics (via READ ONLY transaction + EXISTS subqueries, never
    multi-table LEFT JOIN), and service log tailing.

.PARAMETER Action
    Diagnostic action to execute: status, health, queue-stats, doc-stats, logs, or all (default).

.PARAMETER EnvFile
    Path to the Mivo environment file (default: .env.mivo). Secrets are never printed.

.PARAMETER ComposeFile
    Path to the Mivo Docker Compose file (default: docker-compose.mivo.yml).

.PARAMETER Service
    Compose service name for -Action logs (default: app).

.PARAMETER Tail
    Number of trailing log lines to fetch for -Action logs (default: 80).

.PARAMETER Json
    Emit machine-readable JSON output only (no ANSI/banner text).

.EXAMPLE
    .\scripts\mivo-ops.ps1
    .\scripts\mivo-ops.ps1 -Action health -Json
    .\scripts\mivo-ops.ps1 -Action queue-stats
    .\scripts\mivo-ops.ps1 -Action doc-stats -EnvFile .env.mivo
    .\scripts\mivo-ops.ps1 -Action logs -Service app -Tail 120
#>
[CmdletBinding()]
param(
    [ValidateSet('status', 'health', 'queue-stats', 'doc-stats', 'logs', 'all')]
    [string]$Action = 'all',

    [string]$EnvFile = '.env.mivo',

    [string]$ComposeFile = 'docker-compose.mivo.yml',

    [string]$Service = 'app',

    [int]$Tail = 80,

    [switch]$Json
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Format-WindowsArgument {
    param([AllowEmptyString()][string]$Arg)

    if ($null -eq $Arg -or $Arg.Length -eq 0) {
        return '""'
    }
    if ($Arg -notmatch '[\s"]') {
        return $Arg
    }

    $sb = New-Object 'System.Text.StringBuilder'
    [void]$sb.Append('"')
    $backslashes = 0
    for ($i = 0; $i -lt $Arg.Length; $i++) {
        $ch = $Arg[$i]
        if ($ch -eq '\') {
            $backslashes++
        } elseif ($ch -eq '"') {
            if ($backslashes -gt 0) {
                [void]$sb.Append(('\' * ($backslashes * 2)))
                $backslashes = 0
            }
            [void]$sb.Append('\"')
        } else {
            if ($backslashes -gt 0) {
                [void]$sb.Append(('\' * $backslashes))
                $backslashes = 0
            }
            [void]$sb.Append($ch)
        }
    }
    if ($backslashes -gt 0) {
        [void]$sb.Append(('\' * ($backslashes * 2)))
    }
    [void]$sb.Append('"')
    return $sb.ToString()
}

function Invoke-ExternalCommand {
    param(
        [Parameter(Mandatory = $true)][string]$Executable,
        [string[]]$Arguments = @(),
        [string]$StandardInputText = $null,
        [int]$TimeoutMs = 30000
    )

    $cmd = Get-Command -Name $Executable -ErrorAction SilentlyContinue
    if (-not $cmd) {
        return [pscustomobject]@{
            Found    = $false
            ExitCode = 127
            StdOut   = ''
            StdErr   = ("Executable not found on PATH: {0}" -f $Executable)
            TimedOut = $false
        }
    }

    $psi = New-Object 'System.Diagnostics.ProcessStartInfo'
    $psi.FileName = $cmd.Source
    $psi.Arguments = (@($Arguments) | ForEach-Object { Format-WindowsArgument -Arg $_ }) -join ' '
    $psi.UseShellExecute = $false
    $psi.CreateNoWindow = $true
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.StandardOutputEncoding = [System.Text.Encoding]::UTF8
    $psi.StandardErrorEncoding = [System.Text.Encoding]::UTF8
    $hasStdin = ($null -ne $StandardInputText)
    $psi.RedirectStandardInput = $hasStdin

    $proc = New-Object 'System.Diagnostics.Process'
    $proc.StartInfo = $psi

    try {
        [void]$proc.Start()
        $stdoutTask = $proc.StandardOutput.ReadToEndAsync()
        $stderrTask = $proc.StandardError.ReadToEndAsync()

        if ($hasStdin) {
            $lfText = $StandardInputText -replace "`r`n", "`n"
            $lfText = $lfText -replace "`r", "`n"
            $utf8NoBom = New-Object 'System.Text.UTF8Encoding' ($false)
            $writer = New-Object 'System.IO.StreamWriter' ($proc.StandardInput.BaseStream, $utf8NoBom)
            $writer.NewLine = "`n"
            $writer.Write($lfText)
            $writer.Flush()
            $writer.Dispose()
        }

        $exited = $proc.WaitForExit($TimeoutMs)
        if (-not $exited) {
            try { $proc.Kill() } catch { }
            return [pscustomobject]@{
                Found    = $true
                ExitCode = 124
                StdOut   = ''
                StdErr   = ("Command timed out after {0}ms: {1}" -f $TimeoutMs, $Executable)
                TimedOut = $true
            }
        }

        $stdoutText = $stdoutTask.GetAwaiter().GetResult()
        $stderrText = $stderrTask.GetAwaiter().GetResult()

        return [pscustomobject]@{
            Found    = $true
            ExitCode = [int]$proc.ExitCode
            StdOut   = if ($null -eq $stdoutText) { '' } else { $stdoutText }
            StdErr   = if ($null -eq $stderrText) { '' } else { $stderrText }
            TimedOut = $false
        }
    } catch {
        return [pscustomobject]@{
            Found    = $true
            ExitCode = 1
            StdOut   = ''
            StdErr   = $_.Exception.Message
            TimedOut = $false
        }
    } finally {
        $proc.Dispose()
    }
}

function Get-RepoRoot {
    $gitRes = Invoke-ExternalCommand -Executable 'git' -Arguments @('rev-parse', '--show-toplevel') -TimeoutMs 5000
    if ($gitRes.Found -and $gitRes.ExitCode -eq 0) {
        $top = $gitRes.StdOut.Trim()
        if ($top) {
            return [System.IO.Path]::GetFullPath($top)
        }
    }
    return [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..'))
}

function Resolve-ProjectFilePath {
    param(
        [Parameter(Mandatory = $true)][string]$InputPath,
        [Parameter(Mandatory = $true)][string]$RepoRoot
    )

    if ([System.IO.Path]::IsPathRooted($InputPath)) {
        return [System.IO.Path]::GetFullPath($InputPath)
    }
    if (Test-Path -LiteralPath $InputPath) {
        return [System.IO.Path]::GetFullPath($InputPath)
    }
    return [System.IO.Path]::GetFullPath((Join-Path $RepoRoot $InputPath))
}

function Parse-DotEnvValue {
    param([AllowEmptyString()][string]$RawValue)

    $s = if ($null -eq $RawValue) { '' } else { $RawValue.Trim() }
    if ($s.Length -eq 0) {
        return ''
    }

    if ($s.StartsWith('"')) {
        $endIdx = -1
        for ($i = 1; $i -lt $s.Length; $i++) {
            if ($s[$i] -eq '"' -and $s[$i - 1] -ne '\') {
                $endIdx = $i
                break
            }
        }
        if ($endIdx -ge 1) {
            return $s.Substring(1, $endIdx - 1).Replace('\"', '"').Replace('\\', '\')
        }
        return $s.Trim('"')
    }

    if ($s.StartsWith("'")) {
        $endIdx = $s.IndexOf("'", 1)
        if ($endIdx -ge 1) {
            return $s.Substring(1, $endIdx - 1)
        }
        return $s.Trim("'")
    }

    $commentMatch = [regex]::Match($s, '\s+#.*$')
    if ($commentMatch.Success) {
        $s = $s.Substring(0, $commentMatch.Index).Trim()
    }
    return $s
}

function Read-MivoEnvConfig {
    param([Parameter(Mandatory = $true)][string]$ResolvedEnvPath)

    $cfg = [pscustomobject]@{
        EnvFilePath      = $ResolvedEnvPath
        EnvFileExists    = (Test-Path -LiteralPath $ResolvedEnvPath)
        DbUser           = 'mivo'
        DbName           = 'mivo'
        RedisPassword    = ''
        HasRedisPassword = $false
        FrontendPort     = '80'
        AppPort          = '8080'
    }

    if (-not $cfg.EnvFileExists) {
        return $cfg
    }

    $values = @{}
    $lines = [System.IO.File]::ReadAllLines($ResolvedEnvPath, [System.Text.Encoding]::UTF8)
    foreach ($rawLine in $lines) {
        $line = $rawLine.TrimEnd("`r")
        if ($line -match '^\s*(?:#.*)?$') {
            continue
        }
        if ($line -match '^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$') {
            $key = $Matches[1]
            $val = Parse-DotEnvValue -RawValue $Matches[2]
            $values[$key] = $val
        }
    }

    if ($values.ContainsKey('DB_USER') -and -not [string]::IsNullOrWhiteSpace($values['DB_USER'])) {
        $cfg.DbUser = $values['DB_USER']
    }
    if ($values.ContainsKey('DB_NAME') -and -not [string]::IsNullOrWhiteSpace($values['DB_NAME'])) {
        $cfg.DbName = $values['DB_NAME']
    }
    if ($values.ContainsKey('REDIS_PASSWORD')) {
        $cfg.RedisPassword = $values['REDIS_PASSWORD']
        $cfg.HasRedisPassword = (-not [string]::IsNullOrEmpty($cfg.RedisPassword))
    }
    if ($values.ContainsKey('FRONTEND_PORT') -and -not [string]::IsNullOrWhiteSpace($values['FRONTEND_PORT'])) {
        $cfg.FrontendPort = $values['FRONTEND_PORT']
    }
    if ($values.ContainsKey('APP_PORT') -and -not [string]::IsNullOrWhiteSpace($values['APP_PORT'])) {
        $cfg.AppPort = $values['APP_PORT']
    }

    return $cfg
}

function Test-DockerAvailable {
    $res = Invoke-ExternalCommand -Executable 'docker' -Arguments @('info', '--format', '{{.ServerVersion}}') -TimeoutMs 10000
    if (-not $res.Found) {
        return [pscustomobject]@{
            Available     = $false
            ServerVersion = ''
            Error         = 'docker CLI not found on PATH'
        }
    }
    if ($res.ExitCode -ne 0) {
        $errLines = @($res.StdErr -split "`r?`n" | Where-Object { $_.Trim() })
        $errLine = ($errLines | Where-Object { $_ -notmatch '^\s*WARNING:' } | Select-Object -First 1)
        if (-not $errLine) {
            $errLine = ($errLines | Select-Object -First 1)
        }
        if (-not $errLine) {
            $errLine = ("docker info failed (exit {0})" -f $res.ExitCode)
        }
        return [pscustomobject]@{
            Available     = $false
            ServerVersion = ''
            Error         = ("Docker daemon unavailable: {0}" -f $errLine.Trim())
        }
    }
    return [pscustomobject]@{
        Available     = $true
        ServerVersion = $res.StdOut.Trim()
        Error         = ''
    }
}

function Get-OptionalPropertyValue {
    param(
        [Parameter(Mandatory = $true)]$Object,
        [Parameter(Mandatory = $true)][string]$PropertyName,
        [string]$DefaultValue = ''
    )

    if ($null -eq $Object) {
        return $DefaultValue
    }
    $prop = $Object.PSObject.Properties[$PropertyName]
    if ($null -eq $prop -or $null -eq $prop.Value) {
        return $DefaultValue
    }
    return $prop.Value.ToString()
}

function Get-ComposeBaseArgs {
    param(
        [Parameter(Mandatory = $true)][string]$ComposePath,
        [Parameter(Mandatory = $true)]$EnvConfig
    )

    $argsList = New-Object 'System.Collections.Generic.List[string]'
    $argsList.Add('compose')
    $argsList.Add('-f')
    $argsList.Add($ComposePath)
    if ($EnvConfig.EnvFileExists) {
        $argsList.Add('--env-file')
        $argsList.Add($EnvConfig.EnvFilePath)
    }
    return @($argsList)
}

function Invoke-StatusAction {
    param(
        [Parameter(Mandatory = $true)][string]$ComposePath,
        [Parameter(Mandatory = $true)]$EnvConfig,
        [Parameter(Mandatory = $true)]$DockerState
    )

    if (-not $DockerState.Available) {
        return [pscustomobject]@{
            ok         = $false
            status     = 'unavailable'
            containers = @()
            raw_table  = ''
            error      = $DockerState.Error
        }
    }

    if (-not (Test-Path -LiteralPath $ComposePath)) {
        return [pscustomobject]@{
            ok         = $false
            status     = 'error'
            containers = @()
            raw_table  = ''
            error      = ("Compose file not found: {0}" -f $ComposePath)
        }
    }

    $baseArgs = Get-ComposeBaseArgs -ComposePath $ComposePath -EnvConfig $EnvConfig
    $jsonRes = Invoke-ExternalCommand -Executable 'docker' -Arguments ($baseArgs + @('ps', '--format', 'json')) -TimeoutMs 20000

    if ($jsonRes.ExitCode -eq 0) {
        $containers = New-Object 'System.Collections.Generic.List[psobject]'
        $trimmed = $jsonRes.StdOut.Trim()
        if ($trimmed) {
            $parsedItems = New-Object 'System.Collections.Generic.List[object]'
            if ($trimmed.StartsWith('[')) {
                $arr = $trimmed | ConvertFrom-Json
                foreach ($item in @($arr)) {
                    if ($null -ne $item) { $parsedItems.Add($item) }
                }
            } else {
                foreach ($line in ($trimmed -split "`r?`n")) {
                    $t = $line.Trim()
                    if (-not $t) { continue }
                    $obj = $t | ConvertFrom-Json
                    if ($null -ne $obj) { $parsedItems.Add($obj) }
                }
            }

            foreach ($c in $parsedItems) {
                $containers.Add([pscustomobject]@{
                    service = Get-OptionalPropertyValue -Object $c -PropertyName 'Service'
                    name    = Get-OptionalPropertyValue -Object $c -PropertyName 'Name'
                    state   = Get-OptionalPropertyValue -Object $c -PropertyName 'State'
                    health  = Get-OptionalPropertyValue -Object $c -PropertyName 'Health'
                    status  = Get-OptionalPropertyValue -Object $c -PropertyName 'Status'
                })
            }
        }

        return [pscustomobject]@{
            ok         = $true
            status     = if ($containers.Count -gt 0) { 'ok' } else { 'empty' }
            containers = @($containers)
            raw_table  = ''
            error      = ''
        }
    }

    # Table fallback for older Docker Compose versions without --format json
    $tableRes = Invoke-ExternalCommand -Executable 'docker' -Arguments ($baseArgs + @('ps')) -TimeoutMs 20000
    if ($tableRes.ExitCode -eq 0) {
        return [pscustomobject]@{
            ok         = $true
            status     = 'ok'
            containers = @()
            raw_table  = $tableRes.StdOut.TrimEnd()
            error      = ''
        }
    }

    $errMsg = ($tableRes.StdErr.Trim())
    if (-not $errMsg) { $errMsg = $jsonRes.StdErr.Trim() }
    return [pscustomobject]@{
        ok         = $false
        status     = 'error'
        containers = @()
        raw_table  = ''
        error      = $errMsg
    }
}

function Invoke-HealthAction {
    param([Parameter(Mandatory = $true)]$EnvConfig)

    $curlCmd = Get-Command -Name 'curl.exe' -ErrorAction SilentlyContinue
    if (-not $curlCmd) {
        return [pscustomobject]@{
            ok     = $false
            status = 'unavailable'
            probes = @()
            error  = 'curl.exe not found on PATH'
        }
    }

    $targets = @(
        [pscustomobject]@{
            name          = 'app_health'
            url           = ("http://localhost:{0}/health" -f $EnvConfig.AppPort)
            expected_http = 200
        }
        [pscustomobject]@{
            name          = 'frontend_root'
            url           = ("http://localhost:{0}/" -f $EnvConfig.FrontendPort)
            expected_http = 200
        }
        [pscustomobject]@{
            name          = 'frontend_mcp'
            url           = ("http://localhost:{0}/mcp" -f $EnvConfig.FrontendPort)
            expected_http = 401
        }
    )

    $probes = New-Object 'System.Collections.Generic.List[psobject]'
    $allHealthy = $true

    foreach ($t in $targets) {
        $res = Invoke-ExternalCommand -Executable 'curl.exe' -Arguments @('-sS', '--max-time', '5', '-o', 'NUL', '-w', '%{http_code}', $t.url) -TimeoutMs 10000
        $codeStr = $res.StdOut.Trim()
        $httpCode = 0
        if ($codeStr -match '^\d{3}$') {
            $httpCode = [int]$codeStr
        }
        $healthy = ($res.ExitCode -eq 0) -and ($httpCode -eq $t.expected_http)
        if (-not $healthy) {
            $allHealthy = $false
        }
        $errDetail = ''
        if (-not $healthy) {
            $errDetail = $res.StdErr.Trim()
            if (-not $errDetail -and $httpCode -ne $t.expected_http) {
                $errDetail = ("unexpected HTTP {0} (expected {1})" -f $httpCode, $t.expected_http)
            }
        }
        $probes.Add([pscustomobject]@{
            name          = $t.name
            url           = $t.url
            expected_http = $t.expected_http
            http_code     = $httpCode
            healthy       = $healthy
            error         = $errDetail
        })
    }

    return [pscustomobject]@{
        ok     = $allHealthy
        status = if ($allHealthy) { 'ok' } else { 'degraded' }
        probes = @($probes)
        error  = ''
    }
}

function Invoke-QueueStatsAction {
    param(
        [Parameter(Mandatory = $true)]$EnvConfig,
        [Parameter(Mandatory = $true)]$DockerState
    )

    if (-not $DockerState.Available) {
        return [pscustomobject]@{
            ok       = $false
            status   = 'unavailable'
            keyspace = @()
            queues   = @()
            error    = $DockerState.Error
        }
    }

    $redisSh = @'
set -eu
redis-cli --raw PING >/dev/null
redis-cli INFO keyspace | tr -d '\r' | while IFS= read -r line; do
  case "$line" in
    db*) printf 'KEYSPACE|%s\n' "$line" ;;
  esac
done
queues="$(redis-cli --raw SMEMBERS asynq:queues | tr -d '\r' | sort)"
if [ -n "$queues" ]; then
  printf '%s\n' "$queues" | while IFS= read -r q; do
    [ -n "$q" ] || continue
    pending="$(redis-cli --raw LLEN "asynq:{$q}:pending" | tr -d '\r')"
    active="$(redis-cli --raw LLEN "asynq:{$q}:active" | tr -d '\r')"
    retry="$(redis-cli --raw ZCARD "asynq:{$q}:retry" | tr -d '\r')"
    scheduled="$(redis-cli --raw ZCARD "asynq:{$q}:scheduled" | tr -d '\r')"
    archived="$(redis-cli --raw ZCARD "asynq:{$q}:archived" | tr -d '\r')"
    printf 'QUEUE|%s|%s|%s|%s|%s|%s\n' "$q" "$pending" "$active" "$retry" "$scheduled" "$archived"
  done
fi
'@

    $dockerArgs = New-Object 'System.Collections.Generic.List[string]'
    $dockerArgs.Add('exec')
    $dockerArgs.Add('-i')
    if ($EnvConfig.HasRedisPassword) {
        $dockerArgs.Add('-e')
        $dockerArgs.Add(("REDISCLI_AUTH={0}" -f $EnvConfig.RedisPassword))
    }
    $dockerArgs.Add('Mivo-redis')
    $dockerArgs.Add('sh')

    $res = Invoke-ExternalCommand -Executable 'docker' -Arguments @($dockerArgs) -StandardInputText $redisSh -TimeoutMs 20000
    if ($res.ExitCode -ne 0) {
        $errText = $res.StdErr.Trim()
        if (-not $errText) {
            $errText = ("Mivo-redis query failed (exit {0})" -f $res.ExitCode)
        }
        return [pscustomobject]@{
            ok       = $false
            status   = 'error'
            keyspace = @()
            queues   = @()
            error    = $errText
        }
    }

    $keyspace = New-Object 'System.Collections.Generic.List[string]'
    $queues = New-Object 'System.Collections.Generic.List[psobject]'

    foreach ($rawLine in ($res.StdOut -split "`r?`n")) {
        $line = $rawLine.Trim()
        if (-not $line) { continue }
        if ($line.StartsWith('KEYSPACE|')) {
            $keyspace.Add($line.Substring(9))
        } elseif ($line.StartsWith('QUEUE|')) {
            $parts = $line -split '\|'
            if ($parts.Count -ge 7) {
                $queues.Add([pscustomobject]@{
                    queue     = $parts[1]
                    pending   = [long]$parts[2]
                    active    = [long]$parts[3]
                    retry     = [long]$parts[4]
                    scheduled = [long]$parts[5]
                    archived  = [long]$parts[6]
                })
            }
        }
    }

    return [pscustomobject]@{
        ok       = $true
        status   = 'ok'
        keyspace = @($keyspace)
        queues   = @($queues)
        error    = ''
    }
}

function Invoke-DocStatsAction {
    param(
        [Parameter(Mandatory = $true)]$EnvConfig,
        [Parameter(Mandatory = $true)]$DockerState
    )

    if (-not $DockerState.Available) {
        return [pscustomobject]@{
            ok             = $false
            status         = 'unavailable'
            parse_status   = @()
            summary_status = @()
            coverage       = [pscustomobject]@{
                total_documents = 0
                with_chunks     = 0
                with_embeddings = 0
            }
            space_types    = @()
            error          = $DockerState.Error
        }
    }

    $sql = @'
BEGIN TRANSACTION READ ONLY;
SELECT 'parse_status', COALESCE(NULLIF(parse_status, ''), '(empty)'), COUNT(*)
FROM knowledges
WHERE deleted_at IS NULL
GROUP BY 1, 2
ORDER BY 2;
SELECT 'summary_status', COALESCE(NULLIF(summary_status, ''), '(empty)'), COUNT(*)
FROM knowledges
WHERE deleted_at IS NULL
GROUP BY 1, 2
ORDER BY 2;
SELECT 'coverage', 'total_documents', COUNT(*)
FROM knowledges k
WHERE k.deleted_at IS NULL
UNION ALL
SELECT 'coverage', 'with_chunks', COUNT(*)
FROM knowledges k
WHERE k.deleted_at IS NULL
  AND EXISTS (
      SELECT 1 FROM chunks c
      WHERE c.tenant_id = k.tenant_id
        AND c.knowledge_id = k.id
        AND c.deleted_at IS NULL
  )
UNION ALL
SELECT 'coverage', 'with_embeddings', COUNT(*)
FROM knowledges k
WHERE k.deleted_at IS NULL
  AND EXISTS (
      SELECT 1 FROM embeddings e
      WHERE e.knowledge_id = k.id
  );
SELECT 'space_type', COALESCE(NULLIF(space_type, ''), '(empty)'), COUNT(*)
FROM knowledge_bases
WHERE deleted_at IS NULL
GROUP BY 1, 2
ORDER BY 2;
COMMIT;
'@

    $psqlArgs = @(
        'exec', '-i', 'Mivo-postgres',
        'psql',
        '-U', $EnvConfig.DbUser,
        '-d', $EnvConfig.DbName,
        '-v', 'ON_ERROR_STOP=1',
        '-X', '-q', '-A', '-t', '-F', '|'
    )

    $res = Invoke-ExternalCommand -Executable 'docker' -Arguments $psqlArgs -StandardInputText $sql -TimeoutMs 20000
    if ($res.ExitCode -ne 0) {
        $errText = $res.StdErr.Trim()
        if (-not $errText) {
            $errText = ("Mivo-postgres query failed (exit {0})" -f $res.ExitCode)
        }
        return [pscustomobject]@{
            ok             = $false
            status         = 'error'
            parse_status   = @()
            summary_status = @()
            coverage       = [pscustomobject]@{
                total_documents = 0
                with_chunks     = 0
                with_embeddings = 0
            }
            space_types    = @()
            error          = $errText
        }
    }

    $parseStatus = New-Object 'System.Collections.Generic.List[psobject]'
    $summaryStatus = New-Object 'System.Collections.Generic.List[psobject]'
    $spaceTypes = New-Object 'System.Collections.Generic.List[psobject]'
    $totalDocs = [long]0
    $withChunks = [long]0
    $withEmbeddings = [long]0

    foreach ($rawLine in ($res.StdOut -split "`r?`n")) {
        $line = $rawLine.Trim()
        if (-not $line) { continue }
        $parts = $line -split '\|'
        if ($parts.Count -lt 3) { continue }

        $section = $parts[0]
        $label = $parts[1]
        $count = [long]$parts[2]

        switch ($section) {
            'parse_status' {
                $parseStatus.Add([pscustomobject]@{ status = $label; count = $count })
            }
            'summary_status' {
                $summaryStatus.Add([pscustomobject]@{ status = $label; count = $count })
            }
            'space_type' {
                $spaceTypes.Add([pscustomobject]@{ space_type = $label; count = $count })
            }
            'coverage' {
                switch ($label) {
                    'total_documents' { $totalDocs = $count }
                    'with_chunks'     { $withChunks = $count }
                    'with_embeddings' { $withEmbeddings = $count }
                }
            }
        }
    }

    return [pscustomobject]@{
        ok             = $true
        status         = 'ok'
        parse_status   = @($parseStatus)
        summary_status = @($summaryStatus)
        coverage       = [pscustomobject]@{
            total_documents = $totalDocs
            with_chunks     = $withChunks
            with_embeddings = $withEmbeddings
        }
        space_types    = @($spaceTypes)
        error          = ''
    }
}

function Invoke-LogsAction {
    param(
        [Parameter(Mandatory = $true)][string]$ComposePath,
        [Parameter(Mandatory = $true)]$EnvConfig,
        [Parameter(Mandatory = $true)]$DockerState,
        [Parameter(Mandatory = $true)][string]$ServiceName,
        [Parameter(Mandatory = $true)][int]$TailCount
    )

    $effectiveTail = if ($TailCount -lt 1) { 80 } else { $TailCount }

    if (-not $DockerState.Available) {
        return [pscustomobject]@{
            ok      = $false
            status  = 'unavailable'
            service = $ServiceName
            tail    = $effectiveTail
            lines   = @()
            error   = $DockerState.Error
        }
    }

    if (-not (Test-Path -LiteralPath $ComposePath)) {
        return [pscustomobject]@{
            ok      = $false
            status  = 'error'
            service = $ServiceName
            tail    = $effectiveTail
            lines   = @()
            error   = ("Compose file not found: {0}" -f $ComposePath)
        }
    }

    $baseArgs = Get-ComposeBaseArgs -ComposePath $ComposePath -EnvConfig $EnvConfig
    $logArgs = $baseArgs + @('logs', '--tail', $effectiveTail.ToString(), '--no-color', $ServiceName)
    $res = Invoke-ExternalCommand -Executable 'docker' -Arguments $logArgs -TimeoutMs 30000

    if ($res.ExitCode -ne 0) {
        $errText = $res.StdErr.Trim()
        if (-not $errText) {
            $errText = ("docker compose logs failed (exit {0})" -f $res.ExitCode)
        }
        return [pscustomobject]@{
            ok      = $false
            status  = 'error'
            service = $ServiceName
            tail    = $effectiveTail
            lines   = @()
            error   = $errText
        }
    }

    $combined = $res.StdOut
    if (-not [string]::IsNullOrEmpty($res.StdErr)) {
        $combined = if ($combined) { "{0}`n{1}" -f $combined.TrimEnd("`r", "`n"), $res.StdErr } else { $res.StdErr }
    }
    $logLines = @()
    if (-not [string]::IsNullOrEmpty($combined)) {
        $logLines = @($combined.TrimEnd("`r", "`n") -split "`r?`n")
    }

    return [pscustomobject]@{
        ok      = $true
        status  = 'ok'
        service = $ServiceName
        tail    = $effectiveTail
        lines   = $logLines
        error   = ''
    }
}

function Write-Section {
    param([Parameter(Mandatory = $true)][string]$Title)
    Write-Host ''
    Write-Host ("=== {0} ===" -f $Title) -ForegroundColor Cyan
}

function Write-StatusHuman {
    param([Parameter(Mandatory = $true)]$Result)

    Write-Section 'Compose Status'
    if (-not $Result.ok) {
        Write-Host ("[{0}] {1}" -f $Result.status.ToUpperInvariant(), $Result.error) -ForegroundColor Yellow
        return
    }
    if ($Result.raw_table) {
        Write-Host $Result.raw_table
        return
    }
    $rows = @($Result.containers)
    if ($rows.Count -eq 0) {
        Write-Host 'No containers running for this compose project.' -ForegroundColor Yellow
        return
    }
    Write-Host ("{0,-16}  {1,-22}  {2,-10}  {3,-12}  {4}" -f 'Service', 'Container', 'State', 'Health', 'Status')
    Write-Host ("{0,-16}  {1,-22}  {2,-10}  {3,-12}  {4}" -f ('-' * 16), ('-' * 22), ('-' * 10), ('-' * 12), ('-' * 16))
    foreach ($c in $rows) {
        $color = if ($c.state -eq 'running' -and ($c.health -eq '' -or $c.health -eq 'healthy')) { 'Green' } else { 'Yellow' }
        Write-Host ("{0,-16}  {1,-22}  {2,-10}  {3,-12}  {4}" -f $c.service, $c.name, $c.state, $c.health, $c.status) -ForegroundColor $color
    }
}

function Write-HealthHuman {
    param([Parameter(Mandatory = $true)]$Result)

    Write-Section 'HTTP Health Probes'
    if ($Result.error) {
        Write-Host ("[{0}] {1}" -f $Result.status.ToUpperInvariant(), $Result.error) -ForegroundColor Yellow
        return
    }
    Write-Host ("{0,-15}  {1,-32}  {2,-8}  {3,-8}  {4}" -f 'Probe', 'URL', 'Expected', 'Actual', 'Result')
    Write-Host ("{0,-15}  {1,-32}  {2,-8}  {3,-8}  {4}" -f ('-' * 15), ('-' * 32), ('-' * 8), ('-' * 8), ('-' * 10))
    foreach ($p in @($Result.probes)) {
        $label = if ($p.healthy) { 'OK' } else { 'FAIL' }
        $color = if ($p.healthy) { 'Green' } else { 'Yellow' }
        $detail = if ($p.error) { "{0} ({1})" -f $label, $p.error } else { $label }
        Write-Host ("{0,-15}  {1,-32}  {2,-8}  {3,-8}  {4}" -f $p.name, $p.url, $p.expected_http, $p.http_code, $detail) -ForegroundColor $color
    }
}

function Write-QueueStatsHuman {
    param([Parameter(Mandatory = $true)]$Result)

    Write-Section 'Redis / Asynq Queue Stats'
    if (-not $Result.ok) {
        Write-Host ("[{0}] {1}" -f $Result.status.ToUpperInvariant(), $Result.error) -ForegroundColor Yellow
        return
    }
    $ks = @($Result.keyspace)
    if ($ks.Count -gt 0) {
        Write-Host 'Keyspace:'
        foreach ($line in $ks) {
            Write-Host ("  {0}" -f $line) -ForegroundColor DarkGray
        }
    } else {
        Write-Host 'Keyspace: (empty)' -ForegroundColor DarkGray
    }

    $queues = @($Result.queues)
    if ($queues.Count -eq 0) {
        Write-Host 'Asynq queues: none registered (asynq:queues is empty).' -ForegroundColor DarkGray
        return
    }
    Write-Host ("{0,-24}  {1,8}  {2,8}  {3,8}  {4,9}  {5,8}" -f 'Queue', 'Pending', 'Active', 'Retry', 'Scheduled', 'Archived')
    Write-Host ("{0,-24}  {1,8}  {2,8}  {3,8}  {4,9}  {5,8}" -f ('-' * 24), ('-' * 8), ('-' * 8), ('-' * 8), ('-' * 9), ('-' * 8))
    foreach ($q in $queues) {
        $color = if ($q.archived -gt 0 -or $q.retry -gt 0) { 'Yellow' } else { 'Green' }
        Write-Host ("{0,-24}  {1,8}  {2,8}  {3,8}  {4,9}  {5,8}" -f $q.queue, $q.pending, $q.active, $q.retry, $q.scheduled, $q.archived) -ForegroundColor $color
    }
}

function Write-DocStatsHuman {
    param([Parameter(Mandatory = $true)]$Result)

    Write-Section 'PostgreSQL Document & Space Stats'
    if (-not $Result.ok) {
        Write-Host ("[{0}] {1}" -f $Result.status.ToUpperInvariant(), $Result.error) -ForegroundColor Yellow
        return
    }

    Write-Host ("Documents: total={0}, with_chunks={1}, with_embeddings={2}" -f $Result.coverage.total_documents, $Result.coverage.with_chunks, $Result.coverage.with_embeddings) -ForegroundColor Green

    Write-Host 'By parse_status:'
    $psRows = @($Result.parse_status)
    if ($psRows.Count -eq 0) {
        Write-Host '  (none)' -ForegroundColor DarkGray
    } else {
        foreach ($r in $psRows) {
            Write-Host ("  {0,-20} {1,8}" -f $r.status, $r.count)
        }
    }

    Write-Host 'By summary_status:'
    $ssRows = @($Result.summary_status)
    if ($ssRows.Count -eq 0) {
        Write-Host '  (none)' -ForegroundColor DarkGray
    } else {
        foreach ($r in $ssRows) {
            Write-Host ("  {0,-20} {1,8}" -f $r.status, $r.count)
        }
    }

    Write-Host 'Spaces by space_type:'
    $stRows = @($Result.space_types)
    if ($stRows.Count -eq 0) {
        Write-Host '  (none)' -ForegroundColor DarkGray
    } else {
        foreach ($r in $stRows) {
            Write-Host ("  {0,-20} {1,8}" -f $r.space_type, $r.count)
        }
    }
}

function Write-LogsHuman {
    param([Parameter(Mandatory = $true)]$Result)

    Write-Section ("Logs: {0} (tail {1})" -f $Result.service, $Result.tail)
    if (-not $Result.ok) {
        Write-Host ("[{0}] {1}" -f $Result.status.ToUpperInvariant(), $Result.error) -ForegroundColor Yellow
        return
    }
    $lines = @($Result.lines)
    if ($lines.Count -eq 0) {
        Write-Host '(no log output)' -ForegroundColor DarkGray
        return
    }
    foreach ($line in $lines) {
        Write-Host $line
    }
}

# ---------------------------------------------------------------------------
# Main entry (strictly read-only)
# ---------------------------------------------------------------------------
$repoRoot = Get-RepoRoot
$resolvedEnvPath = Resolve-ProjectFilePath -InputPath $EnvFile -RepoRoot $repoRoot
$resolvedComposePath = Resolve-ProjectFilePath -InputPath $ComposeFile -RepoRoot $repoRoot
$envConfig = Read-MivoEnvConfig -ResolvedEnvPath $resolvedEnvPath

$needsDocker = ($Action -ne 'health')
$dockerState = if ($needsDocker) {
    Test-DockerAvailable
} else {
    [pscustomobject]@{ Available = $null; ServerVersion = ''; Error = '' }
}

$output = [ordered]@{
    timestamp        = (Get-Date).ToUniversalTime().ToString('o')
    action           = $Action
    env_file         = $resolvedEnvPath
    env_file_exists  = $envConfig.EnvFileExists
    compose_file     = $resolvedComposePath
    db_user          = $envConfig.DbUser
    db_name          = $envConfig.DbName
    frontend_port    = $envConfig.FrontendPort
    app_port         = $envConfig.AppPort
    docker_available = $dockerState.Available
}

if (-not $Json) {
    Write-Host ("Mivo Ops Diagnostics (read-only) | Action: {0}" -f $Action) -ForegroundColor Cyan
    Write-Host ("Env: {0} (exists={1}) | Compose: {2}" -f $resolvedEnvPath, $envConfig.EnvFileExists, $resolvedComposePath) -ForegroundColor DarkGray
}

switch ($Action) {
    'status' {
        $res = Invoke-StatusAction -ComposePath $resolvedComposePath -EnvConfig $envConfig -DockerState $dockerState
        $output['status'] = $res
        if (-not $Json) { Write-StatusHuman -Result $res }
    }
    'health' {
        $res = Invoke-HealthAction -EnvConfig $envConfig
        $output['health'] = $res
        if (-not $Json) { Write-HealthHuman -Result $res }
    }
    'queue-stats' {
        $res = Invoke-QueueStatsAction -EnvConfig $envConfig -DockerState $dockerState
        $output['queue_stats'] = $res
        if (-not $Json) { Write-QueueStatsHuman -Result $res }
    }
    'doc-stats' {
        $res = Invoke-DocStatsAction -EnvConfig $envConfig -DockerState $dockerState
        $output['doc_stats'] = $res
        if (-not $Json) { Write-DocStatsHuman -Result $res }
    }
    'logs' {
        $res = Invoke-LogsAction -ComposePath $resolvedComposePath -EnvConfig $envConfig -DockerState $dockerState -ServiceName $Service -TailCount $Tail
        $output['logs'] = $res
        if (-not $Json) { Write-LogsHuman -Result $res }
    }
    'all' {
        $statusRes = Invoke-StatusAction -ComposePath $resolvedComposePath -EnvConfig $envConfig -DockerState $dockerState
        $healthRes = Invoke-HealthAction -EnvConfig $envConfig
        $queueRes = Invoke-QueueStatsAction -EnvConfig $envConfig -DockerState $dockerState
        $docRes = Invoke-DocStatsAction -EnvConfig $envConfig -DockerState $dockerState

        $output['status'] = $statusRes
        $output['health'] = $healthRes
        $output['queue_stats'] = $queueRes
        $output['doc_stats'] = $docRes

        if (-not $Json) {
            Write-StatusHuman -Result $statusRes
            Write-HealthHuman -Result $healthRes
            Write-QueueStatsHuman -Result $queueRes
            Write-DocStatsHuman -Result $docRes
        }
    }
}

if ($Json) {
    ([pscustomobject]$output | ConvertTo-Json -Depth 8)
}

exit 0
