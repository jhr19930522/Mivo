<#
.SYNOPSIS
    Unified Windows-native PowerShell 5.1 verification entrypoint for Mivo.

.DESCRIPTION
    Runs Mivo repository quality gates without depending on bash or make.
    Supports scoped checks, WinLibs MinGW auto-discovery (with CGO_ENABLED=1),
    strict $LASTEXITCODE propagation, and a crisp pass/fail summary table.

.PARAMETER Scope
    One or more scopes to execute:
      all (default), gofmt, go, swagger, lint, frontend, compose, docreader, service-docker.
    Note: 'all' expands to gofmt, go, swagger, lint, frontend, compose, docreader.
    'service-docker' is opt-in and runs ./internal/application/service tests in a Linux Docker container.

.PARAMETER SkipBuild
    Skip 'npm run build-only' during the 'frontend' scope for faster iteration.
    Default is $false (production build runs by default).

.PARAMETER BaseRef
    Git revision used as base for 'gofmt' changed-file detection and 'golangci-lint --new-from-rev'.
    Defaults to merge-base with origin/main when HEAD is ahead of origin/main, otherwise '4d00efb'.

.PARAMETER AllGoFiles
    When running 'gofmt', check all Go files under internal/, cmd/, and docs/ instead of only changed files.

.PARAMETER SandboxSafe
    For running inside a restricted Windows sandbox (blocked 127.0.0.1 loopback, offline DNS, no WSL/POSIX sh):
      - 'frontend': excludes only the 3 Windows-sandbox-blocked test files (mcpProxy.test.ts,
        src/views/chat/components/SandboxTerminal.test.mjs, src/views/integrations/cliIntegration.test.ts).
      - 'go': runs full go vet and go build ./internal/application/service, runs go test -count=1 on all
        sandbox-safe packages, and filters out known sandbox-blocked loopback/DNS transport suites (avoiding
        the >5m embedding retry stall) and 2 upstream Windows TempDir quirks in middleware/handler/router/utils.
    Default (omitted) runs full, strict Go and frontend test suites without exclusions.

.EXAMPLE
    .\scripts\check.ps1
    .\scripts\check.ps1 -Scope compose
    .\scripts\check.ps1 -Scope go,swagger -BaseRef 4d00efb
    .\scripts\check.ps1 -Scope frontend -SandboxSafe -SkipBuild
    .\scripts\check.ps1 -Scope service-docker
#>
[CmdletBinding()]
param(
    [string[]]$Scope = @('all'),

    [switch]$SkipBuild,

    [string]$BaseRef = '',

    [switch]$AllGoFiles,

    [switch]$SandboxSafe
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$script:DefaultMivoBaseRef = '4d00efb'
$script:GoToolchainReady = $false
$script:ResolvedBaseRef = $null
$script:Results = New-Object 'System.Collections.Generic.List[psobject]'

$script:WindowsGoPackages = @(
    './internal/anonymize/...'
    './internal/application/access/...'
    './internal/application/repository'
    './internal/application/repository/retriever/postgres'
    './internal/application/service/basis/...'
    './internal/basisimport/...'
    './internal/handler'
    './internal/router'
    './internal/middleware'
    './internal/mcpserver/...'
    './internal/models/...'
    './internal/sourceloc/...'
    './internal/types/...'
    './internal/utils/...'
)

# Packages under $script:WindowsGoPackages whose tests pass 100% inside the restricted Windows sandbox
# (no loopback 127.0.0.1 binds, no offline DNS lookups, no Windows TempDir quirks).
$script:SandboxSafeGoFullPackages = @(
    './internal/anonymize/...'
    './internal/application/access/...'
    './internal/application/repository'
    './internal/application/repository/retriever/postgres'
    './internal/application/service/basis/...'
    './internal/basisimport/...'
    './internal/mcpserver/...'
    './internal/models/catalog'
    './internal/models/imageprep'
    './internal/models/internal/configcopy'
    './internal/models/providers'
    './internal/models/runtime'
    './internal/models/utils'
    './internal/sourceloc/...'
    './internal/types/...'
    './internal/utils/pinyin'
    './internal/utils/textencoding'
)

# Packages run with surgical -skip filters under -SandboxSafe to exclude only verified
# 127.0.0.1 loopback / miniredis / offline-DNS tests and 2 upstream Windows TempDir quirks.
# Note: upstream HTTP/miniredis transport packages under ./internal/models/{api/...,asr,chat,embedding,
# limiter,parity,rerank,utils/ollama,vlm} (incl. >5m embedding retry stalls) are omitted in -SandboxSafe.
$script:SandboxSafeGoFilteredPackages = @(
    [pscustomobject]@{
        Package = './internal/middleware'
        Skip    = @(
            'TestMultipartFormCleanupRemovesDiskTemporaryFiles'
        )
    }
    [pscustomobject]@{
        Package = './internal/utils'
        Skip    = @(
            'TestSSRFSafeClientStripsAuthTokenOnCrossHostRedirect'
        )
    }
    [pscustomobject]@{
        Package = './internal/handler'
        Skip    = @(
            'TestDataSourceScheduleAPIRejectsInvalidCron'
            'TestCheckASRModelReportsForbiddenAsUnavailable'
            'TestCheckASRModelSucceedsWithTranscript'
            'TestCheckChatModelConnectionTreats400AsReachable'
            'TestCheckChatModelConnectionReportsAuthFailure'
            'TestCheckChatModelConnectionReportsGeminiInvalidKey'
            'TestMCPOAuthCallbackRecyclesOnlyTheAuthorizingUsersConnection'
            'TestMCPOAuthCallbackRecyclesConnectionsOfAReplacedRegistration'
            'TestMCPOAuthRevokeRecyclesOnlyTheRevokingUsersConnection'
            'TestMCPOAuthAssertionGrantStoresTheTokenAndRecyclesTheUsersConnection'
            'TestMCPOAuthAssertionGrantReportsARejectedAssertion'
            'TestMCPOAuthCallbackWithAPreRegisteredClientRecyclesOnlyTheAuthorizingUsersConnection'
            'TestPutTenantParserConfigAdminPreservesRedactedSecrets'
        )
    }
    [pscustomobject]@{
        Package = './internal/router'
        Skip    = @(
            'TestAssistantMCPDirectoryEndToEnd'
            'TestSpaceAutoTagBackfillEndToEndTruncationUnionMergeAndSearch'
            'TestCancelTasksForKnowledgeBaseRescansMutatedPages'
            'TestCancelTasksForKnowledgeBaseRemovesCancelledActiveRetry'
            'TestQueuedKnowledgeIDsCollectsAcrossPagesAndStates'
            'TestQueueStatsDoesNotWarnForQueuesThatDoNotExist'
            'TestRuntimeTaskCursorUsesStateTimeOrderAndSurvivingAnchors'
            'TestListRuntimeTasksPaginatesNewestPendingTasksWithoutOverlap'
        )
    }
)

# Relative paths (forward slashes, under frontend/) excluded only when -SandboxSafe is active.
$script:SandboxSafeFrontendExcludedTests = @(
    'mcpProxy.test.ts'
    'src/views/chat/components/SandboxTerminal.test.mjs'
    'src/views/integrations/cliIntegration.test.ts'
)

function Add-CheckResult {
    param(
        [Parameter(Mandatory = $true)][string]$ScopeName,
        [Parameter(Mandatory = $true)][string]$StepName,
        [Parameter(Mandatory = $true)][ValidateSet('PASS', 'FAIL', 'WARN', 'SKIP')][string]$Status,
        [Parameter(Mandatory = $true)][double]$DurationSeconds,
        [string]$Detail = ''
    )

    $script:Results.Add([pscustomobject]@{
        Scope    = $ScopeName
        Step     = $StepName
        Status   = $Status
        Duration = ('{0:N2}s' -f $DurationSeconds)
        Detail   = $Detail
    })
}

function Write-SectionHeader {
    param([Parameter(Mandatory = $true)][string]$Title)
    Write-Host ''
    Write-Host ("=== {0} ===" -f $Title) -ForegroundColor Cyan
}

function Invoke-Native {
    param(
        [Parameter(Mandatory = $true)][string]$Executable,
        [string[]]$Arguments = @(),
        [switch]$CaptureOutput
    )

    $cmd = Get-Command -Name $Executable -ErrorAction SilentlyContinue
    if (-not $cmd) {
        return [pscustomobject]@{
            ExitCode = 127
            Output   = @("Executable not found on PATH: $Executable")
            Found    = $false
        }
    }

    $displayArgs = ($Arguments | ForEach-Object {
        if ($_ -match '\s') { '"{0}"' -f $_ } else { $_ }
    }) -join ' '
    if (-not $CaptureOutput) {
        Write-Host (">> {0} {1}" -f $Executable, $displayArgs).TrimEnd() -ForegroundColor DarkGray
    }

    $prevEap = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    $global:LASTEXITCODE = 0
    $captured = @()
    try {
        if ($CaptureOutput) {
            if ($Arguments.Count -gt 0) {
                $captured = @(& $cmd.Source @Arguments 2>&1 | ForEach-Object { $_.ToString() })
            } else {
                $captured = @(& $cmd.Source 2>&1 | ForEach-Object { $_.ToString() })
            }
        } else {
            if ($Arguments.Count -gt 0) {
                & $cmd.Source @Arguments | Out-Host
            } else {
                & $cmd.Source | Out-Host
            }
        }
        $exitCode = if ($null -eq $LASTEXITCODE) { 0 } else { [int]$LASTEXITCODE }
    } finally {
        $ErrorActionPreference = $prevEap
    }

    return [pscustomobject]@{
        ExitCode = $exitCode
        Output   = $captured
        Found    = $true
    }
}

function Get-RepoRoot {
    $gitRes = Invoke-Native -Executable 'git' -Arguments @('rev-parse', '--show-toplevel') -CaptureOutput
    if ($gitRes.Found -and $gitRes.ExitCode -eq 0 -and @($gitRes.Output).Count -gt 0) {
        $top = (@($gitRes.Output)[0]).Trim()
        if ($top) {
            return [System.IO.Path]::GetFullPath($top)
        }
    }
    return [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..'))
}

function Resolve-BaseReference {
    if ($null -ne $script:ResolvedBaseRef) {
        return $script:ResolvedBaseRef
    }

    if (-not [string]::IsNullOrWhiteSpace($BaseRef)) {
        $verify = Invoke-Native -Executable 'git' -Arguments @('rev-parse', '--verify', '--quiet', $BaseRef) -CaptureOutput
        if (-not $verify.Found -or $verify.ExitCode -ne 0) {
            throw "Specified -BaseRef '$BaseRef' is not a valid git revision."
        }
        $script:ResolvedBaseRef = $BaseRef.Trim()
        return $script:ResolvedBaseRef
    }

    $headRes = Invoke-Native -Executable 'git' -Arguments @('rev-parse', '--verify', '--quiet', 'HEAD') -CaptureOutput
    $headSha = if ($headRes.ExitCode -eq 0 -and @($headRes.Output).Count -gt 0) { (@($headRes.Output)[0]).Trim() } else { '' }

    $originRes = Invoke-Native -Executable 'git' -Arguments @('rev-parse', '--verify', '--quiet', 'origin/main') -CaptureOutput
    if ($originRes.ExitCode -eq 0) {
        $mbRes = Invoke-Native -Executable 'git' -Arguments @('merge-base', 'HEAD', 'origin/main') -CaptureOutput
        if ($mbRes.ExitCode -eq 0 -and @($mbRes.Output).Count -gt 0) {
            $mbSha = (@($mbRes.Output)[0]).Trim()
            if ($mbSha -and $headSha -and ($mbSha -ne $headSha)) {
                $script:ResolvedBaseRef = $mbSha
                Write-Host ("[base-ref] Auto-detected merge-base with origin/main: {0}" -f $mbSha.Substring(0, [Math]::Min(10, $mbSha.Length))) -ForegroundColor DarkGray
                return $script:ResolvedBaseRef
            }
        }
    }

    $defaultRes = Invoke-Native -Executable 'git' -Arguments @('rev-parse', '--verify', '--quiet', $script:DefaultMivoBaseRef) -CaptureOutput
    if ($defaultRes.ExitCode -eq 0) {
        $script:ResolvedBaseRef = $script:DefaultMivoBaseRef
        Write-Host ("[base-ref] Using Mivo fork base: {0}" -f $script:ResolvedBaseRef) -ForegroundColor DarkGray
        return $script:ResolvedBaseRef
    }

    if ($originRes.ExitCode -eq 0) {
        $script:ResolvedBaseRef = 'origin/main'
        Write-Host "[base-ref] Falling back to origin/main" -ForegroundColor DarkGray
        return $script:ResolvedBaseRef
    }

    $script:ResolvedBaseRef = 'HEAD~1'
    Write-Host "[base-ref] Falling back to HEAD~1" -ForegroundColor DarkGray
    return $script:ResolvedBaseRef
}

function Find-WinLibsMingwBin {
    $candidates = New-Object 'System.Collections.Generic.List[System.IO.DirectoryInfo]'
    $roots = New-Object 'System.Collections.Generic.List[string]'

    if ($env:LOCALAPPDATA) {
        $localWinGet = Join-Path $env:LOCALAPPDATA 'Microsoft\WinGet\Packages'
        if (Test-Path -LiteralPath $localWinGet) {
            $roots.Add($localWinGet)
        }
    }

    # Secondary scan across C:\Users\* profiles (safely skipping inaccessible profiles)
    if (Test-Path -LiteralPath 'C:\Users') {
        $userDirs = @()
        try {
            $userDirs = @(Get-ChildItem -LiteralPath 'C:\Users' -Directory -ErrorAction SilentlyContinue)
        } catch {
            $userDirs = @()
        }
        foreach ($u in $userDirs) {
            try {
                $pkgRoot = Join-Path $u.FullName 'AppData\Local\Microsoft\WinGet\Packages'
                if ((Test-Path -LiteralPath $pkgRoot) -and (-not $roots.Contains($pkgRoot))) {
                    $roots.Add($pkgRoot)
                }
            } catch {
                # Ignore profiles with restricted ACLs
            }
        }
    }

    foreach ($pkgRoot in $roots) {
        $pkgDirs = @()
        try {
            $pkgDirs = @(Get-ChildItem -LiteralPath $pkgRoot -Directory -Filter 'BrechtSanders.WinLibs.*' -ErrorAction SilentlyContinue)
        } catch {
            $pkgDirs = @()
        }
        foreach ($pkg in $pkgDirs) {
            $binPath = Join-Path $pkg.FullName 'mingw64\bin'
            $gccPath = Join-Path $binPath 'gcc.exe'
            if (Test-Path -LiteralPath $gccPath) {
                $candidates.Add((Get-Item -LiteralPath $binPath))
            }
        }
    }

    if ($candidates.Count -eq 0) {
        return $null
    }

    $selected = $candidates | Sort-Object -Property LastWriteTime -Descending | Select-Object -First 1
    return $selected.FullName
}

function Initialize-GoToolchain {
    if ($script:GoToolchainReady) {
        return
    }

    $gcc = Get-Command -Name 'gcc.exe' -ErrorAction SilentlyContinue
    if (-not $gcc) {
        $mingwBin = Find-WinLibsMingwBin
        if ($mingwBin) {
            $env:PATH = "$mingwBin;$env:PATH"
            $gcc = Get-Command -Name 'gcc.exe' -ErrorAction SilentlyContinue
            Write-Host ("[toolchain] Auto-discovered WinLibs MinGW: {0}" -f $mingwBin) -ForegroundColor DarkGray
        } else {
            Write-Warning "gcc.exe not found on PATH or under WinGet BrechtSanders.WinLibs.*; cgo compilation may fail."
        }
    }

    $env:CGO_ENABLED = '1'
    $gccInfo = if ($gcc) { $gcc.Source } else { 'missing' }
    Write-Host ("[toolchain] CGO_ENABLED=1 (gcc: {0})" -f $gccInfo) -ForegroundColor DarkGray
    $script:GoToolchainReady = $true
}

function Invoke-GofmtScope {
    Write-SectionHeader 'Scope: gofmt'
    $sw = [System.Diagnostics.Stopwatch]::StartNew()

    $gofmtCmd = Get-Command -Name 'gofmt' -ErrorAction SilentlyContinue
    if (-not $gofmtCmd) {
        $sw.Stop()
        Add-CheckResult -ScopeName 'gofmt' -StepName 'gofmt-check' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail 'gofmt not found on PATH'
        return
    }

    $unformatted = New-Object 'System.Collections.Generic.List[string]'
    $checkedLabel = ''

    if ($AllGoFiles) {
        $dirs = @(@('internal', 'cmd', 'docs') | Where-Object { Test-Path -LiteralPath $_ })
        if ($dirs.Count -eq 0) {
            $sw.Stop()
            Add-CheckResult -ScopeName 'gofmt' -StepName 'gofmt-check' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail 'No internal/, cmd/, or docs/ directories found'
            return
        }
        Write-Host (">> gofmt -l {0}" -f ($dirs -join ' ')) -ForegroundColor DarkGray
        $res = Invoke-Native -Executable 'gofmt' -Arguments (@('-l') + $dirs) -CaptureOutput
        if ($res.ExitCode -ne 0) {
            $sw.Stop()
            Add-CheckResult -ScopeName 'gofmt' -StepName 'gofmt-check' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("gofmt exited with code {0}" -f $res.ExitCode)
            return
        }
        foreach ($line in @($res.Output)) {
            $trimmed = $line.Trim()
            if ($trimmed) { $unformatted.Add($trimmed) }
        }
        $checkedLabel = ("all Go files under {0}" -f ($dirs -join ', '))
    } else {
        $base = Resolve-BaseReference
        $fileSet = New-Object 'System.Collections.Generic.HashSet[string]' ([System.StringComparer]::OrdinalIgnoreCase)

        $gitQueries = @(
            @('diff', '--name-only', '--diff-filter=ACMRTUXB', ("{0}..HEAD" -f $base), '--', '*.go'),
            @('diff', '--cached', '--name-only', '--diff-filter=ACMRTUXB', '--', '*.go'),
            @('diff', '--name-only', '--diff-filter=ACMRTUXB', '--', '*.go'),
            @('ls-files', '--others', '--exclude-standard', '--', '*.go')
        )

        foreach ($q in $gitQueries) {
            $qRes = Invoke-Native -Executable 'git' -Arguments $q -CaptureOutput
            if (-not $qRes.Found -or $qRes.ExitCode -ne 0) {
                $sw.Stop()
                $errDetail = (@($qRes.Output) -join ' ').Trim()
                Add-CheckResult -ScopeName 'gofmt' -StepName 'gofmt-check' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("git query failed (exit {0}): {1}" -f $qRes.ExitCode, $errDetail)
                return
            }
            foreach ($line in @($qRes.Output)) {
                $p = $line.Trim()
                if ($p -and (Test-Path -LiteralPath $p)) {
                    [void]$fileSet.Add($p)
                }
            }
        }

        $targetFiles = @($fileSet | Sort-Object)
        if ($targetFiles.Count -eq 0) {
            $sw.Stop()
            Write-Host ("No changed Go files relative to {0} (pass -AllGoFiles to check internal/, cmd/, docs/)." -f $base)
            Add-CheckResult -ScopeName 'gofmt' -StepName 'gofmt-check' -Status 'PASS' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("0 changed Go files relative to {0}" -f $base)
            return
        }

        Write-Host ("Checking gofmt on {0} changed Go file(s) relative to {1}..." -f $targetFiles.Count, $base)
        $batchSize = 100
        for ($i = 0; $i -lt $targetFiles.Count; $i += $batchSize) {
            $end = [Math]::Min($i + $batchSize - 1, $targetFiles.Count - 1)
            $batch = @($targetFiles[$i..$end])
            $res = Invoke-Native -Executable 'gofmt' -Arguments (@('-l') + $batch) -CaptureOutput
            if ($res.ExitCode -ne 0) {
                $sw.Stop()
                Add-CheckResult -ScopeName 'gofmt' -StepName 'gofmt-check' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("gofmt exited with code {0}" -f $res.ExitCode)
                return
            }
            foreach ($line in @($res.Output)) {
                $trimmed = $line.Trim()
                if ($trimmed) { $unformatted.Add($trimmed) }
            }
        }
        $checkedLabel = ("{0} changed Go file(s) since {1}" -f $targetFiles.Count, $base)
    }

    $sw.Stop()
    if ($unformatted.Count -gt 0) {
        Write-Host ("Unformatted Go files ({0}):" -f $unformatted.Count) -ForegroundColor Red
        foreach ($f in $unformatted) {
            Write-Host ("  - {0}" -f $f) -ForegroundColor Red
        }
        Write-Host ("Fix: gofmt -w {0}" -f ($unformatted -join ' ')) -ForegroundColor Yellow
        Add-CheckResult -ScopeName 'gofmt' -StepName 'gofmt-check' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("{0} unformatted file(s); run gofmt -w" -f $unformatted.Count)
    } else {
        Write-Host ("gofmt clean ({0})." -f $checkedLabel) -ForegroundColor Green
        Add-CheckResult -ScopeName 'gofmt' -StepName 'gofmt-check' -Status 'PASS' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("clean ({0})" -f $checkedLabel)
    }
}

function Invoke-GoScope {
    Write-SectionHeader 'Scope: go'
    Initialize-GoToolchain

    Write-Host '[note] Windows host run excludes ./internal/application/repository/retriever/sqlite and ./internal/application/service tests because sqlite-vec-go-bindings requires Linux sqlite3.h headers under WinLibs MinGW.' -ForegroundColor Yellow
    Write-Host '[note] To test ./internal/application/service in Linux container (when Docker is running), run: .\scripts\check.ps1 -Scope service-docker' -ForegroundColor Yellow

    # 1. go vet
    $swVet = [System.Diagnostics.Stopwatch]::StartNew()
    $vetRes = Invoke-Native -Executable 'go' -Arguments (@('vet') + $script:WindowsGoPackages)
    $swVet.Stop()
    if ($vetRes.ExitCode -ne 0) {
        Add-CheckResult -ScopeName 'go' -StepName 'go-vet' -Status 'FAIL' -DurationSeconds $swVet.Elapsed.TotalSeconds -Detail ("go vet failed (exit {0})" -f $vetRes.ExitCode)
    } else {
        Add-CheckResult -ScopeName 'go' -StepName 'go-vet' -Status 'PASS' -DurationSeconds $swVet.Elapsed.TotalSeconds -Detail ("{0} package targets vetted" -f $script:WindowsGoPackages.Count)
    }

    # 2. go test -count=1 on Windows-compatible packages (or sandbox-safe subset when -SandboxSafe is active)
    $swTest = [System.Diagnostics.Stopwatch]::StartNew()
    if ($SandboxSafe) {
        $totalSkippedNames = 0
        foreach ($entry in $script:SandboxSafeGoFilteredPackages) {
            $totalSkippedNames += @($entry.Skip).Count
        }
        Write-Host '[note] -SandboxSafe active for go test: omitting loopback-only upstream model transport suites (./internal/models/{api/...,asr,chat,embedding,limiter,parity,rerank,utils/ollama,vlm}) and skipping known loopback/DNS/Windows-TempDir tests in middleware/utils/handler/router.' -ForegroundColor Yellow

        $failedParts = New-Object 'System.Collections.Generic.List[string]'

        $fullRes = Invoke-Native -Executable 'go' -Arguments (@('test', '-count=1') + $script:SandboxSafeGoFullPackages)
        if ($fullRes.ExitCode -ne 0) {
            $failedParts.Add(("full-packages(exit {0})" -f $fullRes.ExitCode))
        }

        foreach ($entry in $script:SandboxSafeGoFilteredPackages) {
            $skipRegex = '^({0})$' -f ($entry.Skip -join '|')
            $partRes = Invoke-Native -Executable 'go' -Arguments @('test', '-count=1', '-skip', $skipRegex, $entry.Package)
            if ($partRes.ExitCode -ne 0) {
                $failedParts.Add(("{0}(exit {1})" -f $entry.Package, $partRes.ExitCode))
            }
        }

        $swTest.Stop()
        if ($failedParts.Count -gt 0) {
            Add-CheckResult -ScopeName 'go' -StepName 'go-test' -Status 'FAIL' -DurationSeconds $swTest.Elapsed.TotalSeconds -Detail ("go test (-SandboxSafe) failed: {0}" -f ($failedParts -join ', '))
        } else {
            Add-CheckResult -ScopeName 'go' -StepName 'go-test' -Status 'PASS' -DurationSeconds $swTest.Elapsed.TotalSeconds -Detail ("{0} full + {1} filtered package targets passed (-SandboxSafe, {2} known test(s) skipped)" -f $script:SandboxSafeGoFullPackages.Count, $script:SandboxSafeGoFilteredPackages.Count, $totalSkippedNames)
        }
    } else {
        $testRes = Invoke-Native -Executable 'go' -Arguments (@('test', '-count=1') + $script:WindowsGoPackages)
        $swTest.Stop()
        if ($testRes.ExitCode -ne 0) {
            Write-Host '[hint] Inside a restricted Windows sandbox where 127.0.0.1/DNS is blocked, re-run with -SandboxSafe.' -ForegroundColor Yellow
            Add-CheckResult -ScopeName 'go' -StepName 'go-test' -Status 'FAIL' -DurationSeconds $swTest.Elapsed.TotalSeconds -Detail ("go test failed (exit {0})" -f $testRes.ExitCode)
        } else {
            Add-CheckResult -ScopeName 'go' -StepName 'go-test' -Status 'PASS' -DurationSeconds $swTest.Elapsed.TotalSeconds -Detail ("{0} Windows-compatible package targets passed" -f $script:WindowsGoPackages.Count)
        }
    }

    # 3. go build ./internal/application/service
    $swBuild = [System.Diagnostics.Stopwatch]::StartNew()
    $buildRes = Invoke-Native -Executable 'go' -Arguments @('build', './internal/application/service')
    $swBuild.Stop()
    if ($buildRes.ExitCode -ne 0) {
        Add-CheckResult -ScopeName 'go' -StepName 'go-build-service' -Status 'FAIL' -DurationSeconds $swBuild.Elapsed.TotalSeconds -Detail ("go build ./internal/application/service failed (exit {0})" -f $buildRes.ExitCode)
    } else {
        Add-CheckResult -ScopeName 'go' -StepName 'go-build-service' -Status 'PASS' -DurationSeconds $swBuild.Elapsed.TotalSeconds -Detail 'compiled ./internal/application/service'
    }
}

function Invoke-ServiceDockerScope {
    param([Parameter(Mandatory = $true)][string]$RepoRoot)

    Write-SectionHeader 'Scope: service-docker'
    $sw = [System.Diagnostics.Stopwatch]::StartNew()

    $dockerInfo = Invoke-Native -Executable 'docker' -Arguments @('info') -CaptureOutput
    if (-not $dockerInfo.Found) {
        $sw.Stop()
        Add-CheckResult -ScopeName 'service-docker' -StepName 'go-test-service-linux' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail 'docker CLI not found on PATH'
        return
    }
    if ($dockerInfo.ExitCode -ne 0) {
        $sw.Stop()
        Write-Host 'Docker daemon is not running or unreachable. Start Docker Desktop and retry: .\scripts\check.ps1 -Scope service-docker' -ForegroundColor Red
        Add-CheckResult -ScopeName 'service-docker' -StepName 'go-test-service-linux' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("docker info failed (exit {0}); is Docker running?" -f $dockerInfo.ExitCode)
        return
    }

    $containerCmd = 'apt-get update -qq && apt-get install -y -qq --no-install-recommends libsqlite3-dev >/dev/null && go test -count=1 ./internal/application/service'
    $dockerArgs = @(
        'run', '--rm',
        '-v', ("{0}:/workspace" -f $RepoRoot),
        '-v', 'mivo-go-mod-cache:/go/pkg/mod',
        '-v', 'mivo-go-build-cache:/root/.cache/go-build',
        '-w', '/workspace',
        '-e', 'CGO_ENABLED=1',
        'golang:1.26-bookworm',
        'sh', '-ec', $containerCmd
    )

    $runRes = Invoke-Native -Executable 'docker' -Arguments $dockerArgs
    $sw.Stop()
    if ($runRes.ExitCode -ne 0) {
        Add-CheckResult -ScopeName 'service-docker' -StepName 'go-test-service-linux' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("Linux container service tests failed (exit {0})" -f $runRes.ExitCode)
    } else {
        Add-CheckResult -ScopeName 'service-docker' -StepName 'go-test-service-linux' -Status 'PASS' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail './internal/application/service passed in golang:1.26-bookworm'
    }
}

function Invoke-SwaggerScope {
    Write-SectionHeader 'Scope: swagger'
    Initialize-GoToolchain

    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $res = Invoke-Native -Executable 'go' -Arguments @('test', '-count=1', './docs/...')
    $sw.Stop()
    if ($res.ExitCode -ne 0) {
        Write-Host 'Swagger docs are out of sync or invalid.' -ForegroundColor Red
        Write-Host 'Fix: go run ./scripts/swagger-gen -o ./docs' -ForegroundColor Yellow
        Add-CheckResult -ScopeName 'swagger' -StepName 'swagger-sync' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("go test ./docs/... failed (exit {0}); run: go run ./scripts/swagger-gen -o ./docs" -f $res.ExitCode)
    } else {
        Add-CheckResult -ScopeName 'swagger' -StepName 'swagger-sync' -Status 'PASS' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail 'go test -count=1 ./docs/... passed'
    }
}

function Find-GolangciLint {
    $cmd = Get-Command -Name 'golangci-lint' -ErrorAction SilentlyContinue
    if ($cmd) {
        return $cmd.Source
    }

    if ($env:GOBIN) {
        $candidate = Join-Path $env:GOBIN 'golangci-lint.exe'
        if (Test-Path -LiteralPath $candidate) { return $candidate }
    }

    $gopathRes = Invoke-Native -Executable 'go' -Arguments @('env', 'GOPATH') -CaptureOutput
    if ($gopathRes.Found -and $gopathRes.ExitCode -eq 0 -and @($gopathRes.Output).Count -gt 0) {
        $gopath = (@($gopathRes.Output)[0]).Trim()
        if ($gopath) {
            $candidate = Join-Path $gopath 'bin\golangci-lint.exe'
            if (Test-Path -LiteralPath $candidate) { return $candidate }
        }
    }

    return $null
}

function Invoke-LintScope {
    param([Parameter(Mandatory = $true)][bool]$ExplicitlyRequested)

    Write-SectionHeader 'Scope: lint'
    $sw = [System.Diagnostics.Stopwatch]::StartNew()

    $lintExe = Find-GolangciLint
    if (-not $lintExe) {
        $sw.Stop()
        $installHint = 'go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest'
        Write-Host 'golangci-lint is not installed.' -ForegroundColor Yellow
        Write-Host ("Install (matches .golangci.yml version: 2): {0}" -f $installHint) -ForegroundColor Yellow
        if ($ExplicitlyRequested) {
            Add-CheckResult -ScopeName 'lint' -StepName 'golangci-lint' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("golangci-lint missing (explicit -Scope lint); install via: {0}" -f $installHint)
        } else {
            Add-CheckResult -ScopeName 'lint' -StepName 'golangci-lint' -Status 'WARN' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("golangci-lint not installed; install via: {0}" -f $installHint)
        }
        return
    }

    Initialize-GoToolchain
    $base = Resolve-BaseReference
    $res = Invoke-Native -Executable $lintExe -Arguments @('run', ("--new-from-rev={0}" -f $base), './...')
    $sw.Stop()
    if ($res.ExitCode -ne 0) {
        Add-CheckResult -ScopeName 'lint' -StepName 'golangci-lint' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("golangci-lint failed (exit {0}, base {1})" -f $res.ExitCode, $base)
    } else {
        Add-CheckResult -ScopeName 'lint' -StepName 'golangci-lint' -Status 'PASS' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("clean from rev {0}" -f $base)
    }
}

function Add-SandboxSafeFrontendTargetsForDir {
    param(
        [Parameter(Mandatory = $true)][string]$DirPath,
        [Parameter(Mandatory = $true)][AllowEmptyString()][string]$RelDir,
        [Parameter(Mandatory = $true)][AllowEmptyCollection()][System.Collections.Generic.HashSet[string]]$ExcludedRelPaths,
        [Parameter(Mandatory = $true)][AllowEmptyCollection()][string[]]$ExcludedDirs,
        [Parameter(Mandatory = $true)][string]$TestRegex,
        [Parameter(Mandatory = $true)][AllowEmptyCollection()][System.Collections.Generic.List[string]]$Targets
    )

    $containsExcluded = ($RelDir -eq '')
    if (-not $containsExcluded) {
        $prefix = "{0}/" -f $RelDir
        foreach ($excludedPath in $ExcludedRelPaths) {
            if ($excludedPath.StartsWith($prefix, [System.StringComparison]::OrdinalIgnoreCase)) {
                $containsExcluded = $true
                break
            }
        }
    }

    if (-not $containsExcluded) {
        $hasTest = @(Get-ChildItem -LiteralPath $DirPath -Recurse -File -ErrorAction SilentlyContinue |
            Where-Object { $_.Name -match $TestRegex } |
            Select-Object -First 1)
        if ($hasTest.Count -gt 0) {
            $Targets.Add(("{0}/**/*.test.{{ts,tsx,js,mjs,cjs}}" -f $RelDir))
        }
        return
    }

    $directFiles = @(Get-ChildItem -LiteralPath $DirPath -File -ErrorAction SilentlyContinue |
        Where-Object { $_.Name -match $TestRegex } |
        Sort-Object -Property Name)
    foreach ($file in $directFiles) {
        $relFile = if ($RelDir) { "{0}/{1}" -f $RelDir, $file.Name } else { $file.Name }
        if (-not $ExcludedRelPaths.Contains($relFile)) {
            $Targets.Add($relFile)
        }
    }

    $childDirs = @(Get-ChildItem -LiteralPath $DirPath -Directory -ErrorAction SilentlyContinue |
        Where-Object { $ExcludedDirs -notcontains $_.Name } |
        Sort-Object -Property Name)
    foreach ($child in $childDirs) {
        $childRel = if ($RelDir) { "{0}/{1}" -f $RelDir, $child.Name } else { $child.Name }
        Add-SandboxSafeFrontendTargetsForDir `
            -DirPath $child.FullName `
            -RelDir $childRel `
            -ExcludedRelPaths $ExcludedRelPaths `
            -ExcludedDirs $ExcludedDirs `
            -TestRegex $TestRegex `
            -Targets $Targets
    }
}

function Get-SandboxSafeFrontendTestTargets {
    param([Parameter(Mandatory = $true)][string]$FrontendDir)

    $targets = New-Object 'System.Collections.Generic.List[string]'
    $excludedDirs = @('node_modules', 'dist', '.git', '.vite', 'coverage')
    $testRegex = '\.test\.(m?js|cjs|tsx?)$'
    $excludedSet = New-Object 'System.Collections.Generic.HashSet[string]' ([System.StringComparer]::OrdinalIgnoreCase)
    foreach ($rel in $script:SandboxSafeFrontendExcludedTests) {
        [void]$excludedSet.Add($rel.Replace('\', '/'))
    }

    Add-SandboxSafeFrontendTargetsForDir `
        -DirPath $FrontendDir `
        -RelDir '' `
        -ExcludedRelPaths $excludedSet `
        -ExcludedDirs $excludedDirs `
        -TestRegex $testRegex `
        -Targets $targets

    return @($targets)
}

function Invoke-FrontendScope {
    param([Parameter(Mandatory = $true)][string]$RepoRoot)

    Write-SectionHeader 'Scope: frontend'
    $frontendDir = Join-Path $RepoRoot 'frontend'
    $pkgJson = Join-Path $frontendDir 'package.json'
    $nodeModules = Join-Path $frontendDir 'node_modules'

    if (-not (Test-Path -LiteralPath $pkgJson)) {
        Add-CheckResult -ScopeName 'frontend' -StepName 'preflight' -Status 'FAIL' -DurationSeconds 0 -Detail 'frontend/package.json not found'
        return
    }
    if (-not (Test-Path -LiteralPath $nodeModules)) {
        Write-Host 'frontend/node_modules not found. Install dependencies with "npm ci" inside frontend/ (or link from main repo in a worktree via mklink /J).' -ForegroundColor Red
        Add-CheckResult -ScopeName 'frontend' -StepName 'preflight' -Status 'FAIL' -DurationSeconds 0 -Detail 'frontend/node_modules missing'
        return
    }
    if (-not (Get-Command -Name 'npm' -ErrorAction SilentlyContinue)) {
        Add-CheckResult -ScopeName 'frontend' -StepName 'preflight' -Status 'FAIL' -DurationSeconds 0 -Detail 'npm not found on PATH'
        return
    }

    Push-Location -LiteralPath $frontendDir
    try {
        # 1. check-i18n
        $sw = [System.Diagnostics.Stopwatch]::StartNew()
        $r1 = Invoke-Native -Executable 'npm' -Arguments @('run', 'check-i18n')
        $sw.Stop()
        if ($r1.ExitCode -ne 0) {
            Add-CheckResult -ScopeName 'frontend' -StepName 'check-i18n' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("npm run check-i18n failed (exit {0})" -f $r1.ExitCode)
        } else {
            Add-CheckResult -ScopeName 'frontend' -StepName 'check-i18n' -Status 'PASS' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail 'i18n locale audit passed'
        }

        # 2. type-check
        $sw = [System.Diagnostics.Stopwatch]::StartNew()
        $r2 = Invoke-Native -Executable 'npm' -Arguments @('run', 'type-check')
        $sw.Stop()
        if ($r2.ExitCode -ne 0) {
            Add-CheckResult -ScopeName 'frontend' -StepName 'type-check' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("npm run type-check failed (exit {0})" -f $r2.ExitCode)
        } else {
            Add-CheckResult -ScopeName 'frontend' -StepName 'type-check' -Status 'PASS' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail 'vue-tsc --build passed'
        }

        # 3. tests (full npm test by default; -SandboxSafe excludes the 3 Windows-sandbox-blocked test files)
        $sw = [System.Diagnostics.Stopwatch]::StartNew()
        if ($SandboxSafe) {
            $targets = @(Get-SandboxSafeFrontendTestTargets -FrontendDir $frontendDir)
            if ($targets.Count -eq 0) {
                $sw.Stop()
                Add-CheckResult -ScopeName 'frontend' -StepName 'test' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail 'No frontend test targets discovered in -SandboxSafe mode'
            } else {
                Write-Host ("[note] -SandboxSafe active: excluding {0} Windows-sandbox-blocked test file(s): {1}" -f $script:SandboxSafeFrontendExcludedTests.Count, ($script:SandboxSafeFrontendExcludedTests -join ', ')) -ForegroundColor Yellow
                $r3 = Invoke-Native -Executable 'npm' -Arguments (@('test', '--') + $targets)
                $sw.Stop()
                if ($r3.ExitCode -ne 0) {
                    Add-CheckResult -ScopeName 'frontend' -StepName 'test' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("frontend tests failed in -SandboxSafe mode (exit {0})" -f $r3.ExitCode)
                } else {
                    Add-CheckResult -ScopeName 'frontend' -StepName 'test' -Status 'PASS' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("all sandbox-safe frontend tests passed (-SandboxSafe, {0} excluded)" -f $script:SandboxSafeFrontendExcludedTests.Count)
                }
            }
        } else {
            $r3 = Invoke-Native -Executable 'npm' -Arguments @('test')
            $sw.Stop()
            if ($r3.ExitCode -ne 0) {
                Write-Host '[hint] Inside a restricted Windows sandbox (blocked 127.0.0.1 / WSL bash / POSIX sh), re-run with -SandboxSafe.' -ForegroundColor Yellow
                Add-CheckResult -ScopeName 'frontend' -StepName 'test' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("npm test failed (exit {0})" -f $r3.ExitCode)
            } else {
                Add-CheckResult -ScopeName 'frontend' -StepName 'test' -Status 'PASS' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail 'npm test passed'
            }
        }

        # 4. build-only (runs by default unless -SkipBuild is set)
        if ($SkipBuild) {
            Write-Host '[note] Skipping npm run build-only (-SkipBuild specified).' -ForegroundColor Yellow
            Add-CheckResult -ScopeName 'frontend' -StepName 'build-only' -Status 'SKIP' -DurationSeconds 0 -Detail 'skipped via -SkipBuild'
        } else {
            $sw = [System.Diagnostics.Stopwatch]::StartNew()
            $r4 = Invoke-Native -Executable 'npm' -Arguments @('run', 'build-only')
            $sw.Stop()
            if ($r4.ExitCode -ne 0) {
                Add-CheckResult -ScopeName 'frontend' -StepName 'build-only' -Status 'FAIL' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail ("npm run build-only failed (exit {0})" -f $r4.ExitCode)
            } else {
                Add-CheckResult -ScopeName 'frontend' -StepName 'build-only' -Status 'PASS' -DurationSeconds $sw.Elapsed.TotalSeconds -Detail 'vite build passed'
            }
        }
    } finally {
        Pop-Location
    }
}

function Strip-YamlScalarValue {
    param([string]$Raw)

    $s = $Raw.Trim()
    if ($s.Length -ge 2) {
        if (($s.StartsWith('"') -and $s.EndsWith('"')) -or ($s.StartsWith("'") -and $s.EndsWith("'"))) {
            return $s.Substring(1, $s.Length - 2)
        }
    }
    # Strip trailing unquoted YAML comment
    $commentIdx = $s.IndexOf(' #')
    if ($commentIdx -ge 0) {
        $s = $s.Substring(0, $commentIdx).Trim()
    }
    return $s
}

function Parse-ComposeBuildServices {
    param([Parameter(Mandatory = $true)][string]$ComposeFilePath)

    $lines = @(Get-Content -LiteralPath $ComposeFilePath -Encoding UTF8)
    $services = New-Object 'System.Collections.Generic.List[psobject]'

    $inServices = $false
    $serviceIndent = -1
    $servicePropIndent = -1
    $currentService = $null
    $inBuild = $false
    $buildIndent = -1
    $buildPropIndent = -1
    $inArgs = $false
    $argsIndent = -1

    for ($idx = 0; $idx -lt $lines.Count; $idx++) {
        $line = $lines[$idx]
        if ($line -match '^\s*(?:#.*)?$') {
            continue
        }

        $indent = ($line.Length - $line.TrimStart(' ').Length)
        $trimmed = $line.TrimStart(' ')

        # Top-level section boundary (indent 0)
        if ($indent -eq 0) {
            $inBuild = $false
            $inArgs = $false
            $servicePropIndent = -1
            $buildPropIndent = -1
            $currentService = $null
            if ($trimmed -match '^services\s*:') {
                $inServices = $true
                $serviceIndent = -1
            } else {
                $inServices = $false
            }
            continue
        }

        if (-not $inServices) {
            continue
        }

        if ($serviceIndent -lt 0) {
            $serviceIndent = $indent
        }

        # Close args block when indentation returns to or below argsIndent,
        # except when a YAML list item ('- ...') is aligned directly under 'args:'.
        if ($inArgs) {
            $isAlignedListItem = ($indent -eq $argsIndent) -and ($trimmed.StartsWith('-'))
            if (($indent -le $argsIndent) -and (-not $isAlignedListItem)) {
                $inArgs = $false
            }
        }

        if ($inBuild -and ($indent -le $buildIndent)) {
            $inBuild = $false
            $inArgs = $false
            $buildPropIndent = -1
        }

        # New service definition
        if ($indent -eq $serviceIndent) {
            $inBuild = $false
            $inArgs = $false
            $servicePropIndent = -1
            $buildPropIndent = -1
            if ($trimmed -match '^([A-Za-z0-9_.-]+)\s*:') {
                $currentService = [pscustomobject]@{
                    Name       = $Matches[1]
                    HasBuild   = $false
                    Context    = '.'
                    Dockerfile = 'Dockerfile'
                    Args       = (New-Object 'System.Collections.Generic.List[string]')
                }
                $services.Add($currentService)
            } else {
                $currentService = $null
            }
            continue
        }

        if ($null -eq $currentService) {
            continue
        }

        if ($servicePropIndent -lt 0) {
            $servicePropIndent = $indent
        }

        # Inside build.args block
        if ($inArgs) {
            if ($trimmed -match '^-\s*["'']?([A-Za-z_][A-Za-z0-9_]*)') {
                $argName = $Matches[1]
                if (-not $currentService.Args.Contains($argName)) {
                    $currentService.Args.Add($argName)
                }
            } elseif ($trimmed -match '^["'']?([A-Za-z_][A-Za-z0-9_]*)["'']?\s*:') {
                $argName = $Matches[1]
                if (-not $currentService.Args.Contains($argName)) {
                    $currentService.Args.Add($argName)
                }
            }
            continue
        }

        # Inside build block
        if ($inBuild) {
            if ($buildPropIndent -lt 0) {
                $buildPropIndent = $indent
            }
            if ($indent -ne $buildPropIndent) {
                continue
            }
            if ($trimmed -match '^context\s*:\s*(.+)$') {
                $currentService.Context = Strip-YamlScalarValue -Raw $Matches[1]
            } elseif ($trimmed -match '^dockerfile\s*:\s*(.+)$') {
                $currentService.Dockerfile = Strip-YamlScalarValue -Raw $Matches[1]
            } elseif ($trimmed -match '^args\s*:\s*(.*)$') {
                $rest = Strip-YamlScalarValue -Raw $Matches[1]
                if (-not $rest) {
                    $inArgs = $true
                    $argsIndent = $indent
                }
            }
            continue
        }

        # Direct child of a service: detect 'build:'
        if (($indent -eq $servicePropIndent) -and ($trimmed -match '^build\s*:\s*(.*)$')) {
            $currentService.HasBuild = $true
            $buildVal = Strip-YamlScalarValue -Raw $Matches[1]
            if ($buildVal) {
                $currentService.Context = $buildVal
            } else {
                $inBuild = $true
                $buildIndent = $indent
                $buildPropIndent = -1
            }
        }
    }

    return @($services | Where-Object { $_.HasBuild })
}

function Parse-DockerfileArgs {
    param([Parameter(Mandatory = $true)][string]$DockerfilePath)

    $rawLines = @(Get-Content -LiteralPath $DockerfilePath -Encoding UTF8)
    $logicalLines = New-Object 'System.Collections.Generic.List[string]'
    $buffer = ''

    foreach ($raw in $rawLines) {
        $line = $raw.TrimEnd("`r")
        if ([string]::IsNullOrEmpty($buffer)) {
            if ($line -match '^\s*(?:#.*)?$') {
                continue
            }
        } else {
            # Ignore comment lines embedded in a line continuation
            if ($line -match '^\s*#') {
                continue
            }
        }

        if ($line -match '^(.*)\\\s*$') {
            $buffer += $Matches[1] + ' '
        } else {
            $buffer += $line
            $logicalLines.Add($buffer)
            $buffer = ''
        }
    }
    if (-not [string]::IsNullOrEmpty($buffer)) {
        $logicalLines.Add($buffer)
    }

    $declared = New-Object 'System.Collections.Generic.HashSet[string]' ([System.StringComparer]::Ordinal)

    foreach ($logical in $logicalLines) {
        if ($logical -match '^\s*(?i:ARG)\s+(.+)$') {
            $rest = $Matches[1].Trim()
            # Tokenize respecting quoted default values (e.g. ARG A="foo bar" B=2)
            $tokenMatches = [regex]::Matches($rest, '(?:[^\s"''=]+=(?:"(?:\\.|[^"])*"|''[^'']*''|\S*)|[^\s"'']+)')
            foreach ($tm in $tokenMatches) {
                $tok = $tm.Value
                if ($tok -match '^([A-Za-z_][A-Za-z0-9_]*)(?:=.*)?$') {
                    [void]$declared.Add($Matches[1])
                }
            }
        }
    }

    return ,$declared
}

function Invoke-ComposeScope {
    param([Parameter(Mandatory = $true)][string]$RepoRoot)

    Write-SectionHeader 'Scope: compose'

    # 1. Verify docker-compose.mivo.yml build.args match Dockerfile ARG declarations
    $swArgs = [System.Diagnostics.Stopwatch]::StartNew()
    $composePath = Join-Path $RepoRoot 'docker-compose.mivo.yml'
    if (-not (Test-Path -LiteralPath $composePath)) {
        $swArgs.Stop()
        Add-CheckResult -ScopeName 'compose' -StepName 'dockerfile-build-args' -Status 'FAIL' -DurationSeconds $swArgs.Elapsed.TotalSeconds -Detail 'docker-compose.mivo.yml not found'
    } else {
        $dockerBuiltinArgs = New-Object 'System.Collections.Generic.HashSet[string]' ([System.StringComparer]::Ordinal)
        foreach ($builtin in @('HTTP_PROXY', 'HTTPS_PROXY', 'FTP_PROXY', 'NO_PROXY', 'ALL_PROXY', 'http_proxy', 'https_proxy', 'ftp_proxy', 'no_proxy', 'all_proxy')) {
            [void]$dockerBuiltinArgs.Add($builtin)
        }

        $buildServices = @(Parse-ComposeBuildServices -ComposeFilePath $composePath)
        if ($buildServices.Count -eq 0) {
            $swArgs.Stop()
            Add-CheckResult -ScopeName 'compose' -StepName 'dockerfile-build-args' -Status 'FAIL' -DurationSeconds $swArgs.Elapsed.TotalSeconds -Detail 'No build services parsed from docker-compose.mivo.yml'
        } else {
            $failures = New-Object 'System.Collections.Generic.List[string]'
            $checkedArgCount = 0

            foreach ($svc in $buildServices) {
                $contextPath = [System.IO.Path]::GetFullPath((Join-Path $RepoRoot $svc.Context))
                $dockerfilePath = [System.IO.Path]::GetFullPath((Join-Path $contextPath $svc.Dockerfile))
                $relDockerfile = $dockerfilePath
                if ($dockerfilePath.StartsWith($RepoRoot, [System.StringComparison]::OrdinalIgnoreCase)) {
                    $relDockerfile = $dockerfilePath.Substring($RepoRoot.Length).TrimStart('\', '/').Replace('\', '/')
                }

                if (-not (Test-Path -LiteralPath $dockerfilePath)) {
                    $msg = ("service '{0}': Dockerfile not found at {1}" -f $svc.Name, $relDockerfile)
                    Write-Host ("[FAIL] {0}" -f $msg) -ForegroundColor Red
                    $failures.Add($msg)
                    continue
                }

                $declaredArgs = Parse-DockerfileArgs -DockerfilePath $dockerfilePath
                $missing = New-Object 'System.Collections.Generic.List[string]'
                foreach ($argName in $svc.Args) {
                    $checkedArgCount++
                    if ((-not $declaredArgs.Contains($argName)) -and (-not $dockerBuiltinArgs.Contains($argName))) {
                        $missing.Add($argName)
                    }
                }

                if ($missing.Count -gt 0) {
                    $msg = ("service '{0}' ({1}) missing ARG: {2}" -f $svc.Name, $relDockerfile, ($missing -join ', '))
                    Write-Host ("[FAIL] {0}" -f $msg) -ForegroundColor Red
                    $failures.Add($msg)
                } else {
                    Write-Host ("[OK]   service '{0}' ({1}): {2} build arg(s) verified" -f $svc.Name, $relDockerfile, $svc.Args.Count) -ForegroundColor Green
                }
            }

            $swArgs.Stop()
            if ($failures.Count -gt 0) {
                Add-CheckResult -ScopeName 'compose' -StepName 'dockerfile-build-args' -Status 'FAIL' -DurationSeconds $swArgs.Elapsed.TotalSeconds -Detail ($failures -join '; ')
            } else {
                Add-CheckResult -ScopeName 'compose' -StepName 'dockerfile-build-args' -Status 'PASS' -DurationSeconds $swArgs.Elapsed.TotalSeconds -Detail ("{0} build service(s), {1} arg(s) matched" -f $buildServices.Count, $checkedArgCount)
            }
        }
    }

    # 2. Scan .env.mivo.example for real secret patterns
    $swEnv = [System.Diagnostics.Stopwatch]::StartNew()
    $envExamplePath = Join-Path $RepoRoot '.env.mivo.example'
    if (-not (Test-Path -LiteralPath $envExamplePath)) {
        $swEnv.Stop()
        Add-CheckResult -ScopeName 'compose' -StepName 'env-example-secrets' -Status 'FAIL' -DurationSeconds $swEnv.Elapsed.TotalSeconds -Detail '.env.mivo.example not found'
    } else {
        $secretRules = @(
            [pscustomobject]@{ Name = 'Google API key (AIza)';     Pattern = '(?<![A-Za-z0-9_])AIza' },
            [pscustomobject]@{ Name = 'Secret key prefix (sk-)';   Pattern = '(?<![A-Za-z0-9_])sk-[A-Za-z0-9]' },
            [pscustomobject]@{ Name = 'GitHub token (ghp_)';       Pattern = '(?<![A-Za-z0-9_])ghp_' },
            [pscustomobject]@{ Name = 'GitHub fine-grained token'; Pattern = '(?<![A-Za-z0-9_])github_pat_' },
            [pscustomobject]@{ Name = 'AWS access key (AKIA)';     Pattern = '(?<![A-Za-z0-9_])AKIA[0-9A-Z]{16}' },
            [pscustomobject]@{ Name = 'Private key PEM block';     Pattern = '-----BEGIN [A-Z ]*PRIVATE KEY-----' }
        )

        $envLines = @(Get-Content -LiteralPath $envExamplePath -Encoding UTF8)
        $findings = New-Object 'System.Collections.Generic.List[string]'

        for ($i = 0; $i -lt $envLines.Count; $i++) {
            $lineNo = $i + 1
            $lineText = $envLines[$i]
            foreach ($rule in $secretRules) {
                if ([regex]::IsMatch($lineText, $rule.Pattern)) {
                    $keyName = '<line>'
                    if ($lineText -match '^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=') {
                        $keyName = $Matches[1]
                    }
                    $finding = (".env.mivo.example:{0} ({1}) matched {2}" -f $lineNo, $keyName, $rule.Name)
                    Write-Host ("[FAIL] {0}" -f $finding) -ForegroundColor Red
                    $findings.Add($finding)
                }
            }
        }

        $swEnv.Stop()
        if ($findings.Count -gt 0) {
            Add-CheckResult -ScopeName 'compose' -StepName 'env-example-secrets' -Status 'FAIL' -DurationSeconds $swEnv.Elapsed.TotalSeconds -Detail ($findings -join '; ')
        } else {
            Write-Host '[OK]   .env.mivo.example contains no real secret patterns.' -ForegroundColor Green
            Add-CheckResult -ScopeName 'compose' -StepName 'env-example-secrets' -Status 'PASS' -DurationSeconds $swEnv.Elapsed.TotalSeconds -Detail '.env.mivo.example clean'
        }
    }
}

function Find-PythonExecutable {
    foreach ($candidate in @('python', 'python3', 'py')) {
        $cmd = Get-Command -Name $candidate -ErrorAction SilentlyContinue
        if ($cmd) {
            return $candidate
        }
    }
    return $null
}

function Find-UvExecutable {
    $cmd = Get-Command -Name 'uv' -ErrorAction SilentlyContinue
    if ($cmd) {
        return $cmd.Source
    }
    if ($env:USERPROFILE) {
        $localUv = Join-Path $env:USERPROFILE '.local\bin\uv.exe'
        if (Test-Path -LiteralPath $localUv) {
            return $localUv
        }
    }
    return $null
}

function Invoke-DocreaderScope {
    param([Parameter(Mandatory = $true)][string]$RepoRoot)

    Write-SectionHeader 'Scope: docreader'
    $docreaderDir = Join-Path $RepoRoot 'docreader'
    if (-not (Test-Path -LiteralPath $docreaderDir)) {
        Add-CheckResult -ScopeName 'docreader' -StepName 'compileall' -Status 'FAIL' -DurationSeconds 0 -Detail 'docreader directory not found'
        return
    }

    # 1. python -m compileall -q docreader (excluding .venv if present)
    $swCompile = [System.Diagnostics.Stopwatch]::StartNew()
    $pythonExe = Find-PythonExecutable
    if (-not $pythonExe) {
        $swCompile.Stop()
        Add-CheckResult -ScopeName 'docreader' -StepName 'compileall' -Status 'FAIL' -DurationSeconds $swCompile.Elapsed.TotalSeconds -Detail 'python not found on PATH'
    } else {
        $compileArgs = if ($pythonExe -eq 'py') {
            @('-3', '-m', 'compileall', '-q', '-x', '[/\\]\.venv[/\\]', 'docreader')
        } else {
            @('-m', 'compileall', '-q', '-x', '[/\\]\.venv[/\\]', 'docreader')
        }
        $cRes = Invoke-Native -Executable $pythonExe -Arguments $compileArgs
        $swCompile.Stop()
        if ($cRes.ExitCode -ne 0) {
            Add-CheckResult -ScopeName 'docreader' -StepName 'compileall' -Status 'FAIL' -DurationSeconds $swCompile.Elapsed.TotalSeconds -Detail ("python -m compileall failed (exit {0})" -f $cRes.ExitCode)
        } else {
            Add-CheckResult -ScopeName 'docreader' -StepName 'compileall' -Status 'PASS' -DurationSeconds $swCompile.Elapsed.TotalSeconds -Detail 'python -m compileall -q docreader passed'
        }
    }

    # 2. unittest when docreader/.venv exists
    $swUnit = [System.Diagnostics.Stopwatch]::StartNew()
    $venvDir = Join-Path $docreaderDir '.venv'
    if (-not (Test-Path -LiteralPath $venvDir)) {
        $swUnit.Stop()
        $setupCmd = 'uv sync --project docreader --locked --no-dev'
        Write-Host '[warn] docreader/.venv not found; skipping docreader unit tests.' -ForegroundColor Yellow
        Write-Host ("       Setup command: {0}" -f $setupCmd) -ForegroundColor Yellow
        Add-CheckResult -ScopeName 'docreader' -StepName 'unittest' -Status 'WARN' -DurationSeconds $swUnit.Elapsed.TotalSeconds -Detail ("docreader/.venv missing; run: {0}" -f $setupCmd)
        return
    }

    $uvExe = Find-UvExecutable
    if (-not $uvExe) {
        $swUnit.Stop()
        Add-CheckResult -ScopeName 'docreader' -StepName 'unittest' -Status 'FAIL' -DurationSeconds $swUnit.Elapsed.TotalSeconds -Detail 'docreader/.venv exists but uv was not found on PATH'
        return
    }

    $uRes = Invoke-Native -Executable $uvExe -Arguments @('run', '--project', 'docreader', 'python', '-m', 'unittest', 'discover', '-s', 'docreader/tests', '-p', 'test_*.py')
    $swUnit.Stop()
    if ($uRes.ExitCode -ne 0) {
        Add-CheckResult -ScopeName 'docreader' -StepName 'unittest' -Status 'FAIL' -DurationSeconds $swUnit.Elapsed.TotalSeconds -Detail ("docreader unittest failed (exit {0})" -f $uRes.ExitCode)
    } else {
        Add-CheckResult -ScopeName 'docreader' -StepName 'unittest' -Status 'PASS' -DurationSeconds $swUnit.Elapsed.TotalSeconds -Detail 'docreader unit tests passed'
    }
}

function Write-SummaryTable {
    Write-Host ''
    Write-Host '=== Verification Summary ===' -ForegroundColor Cyan

    if ($script:Results.Count -eq 0) {
        Write-Host 'No checks executed.' -ForegroundColor Yellow
        return
    }

    $wScope = [Math]::Max(5, (($script:Results | ForEach-Object { $_.Scope.Length } | Measure-Object -Maximum).Maximum))
    $wStep = [Math]::Max(4, (($script:Results | ForEach-Object { $_.Step.Length } | Measure-Object -Maximum).Maximum))
    $wStatus = 6
    $wDur = [Math]::Max(8, (($script:Results | ForEach-Object { $_.Duration.Length } | Measure-Object -Maximum).Maximum))

    $fmt = "{0,-$wScope}  {1,-$wStep}  {2,-$wStatus}  {3,$wDur}  {4}"
    Write-Host ($fmt -f 'Scope', 'Step', 'Status', 'Duration', 'Detail')
    Write-Host ($fmt -f ('-' * $wScope), ('-' * $wStep), ('-' * $wStatus), ('-' * $wDur), '------')

    foreach ($row in $script:Results) {
        $color = switch ($row.Status) {
            'PASS' { 'Green' }
            'FAIL' { 'Red' }
            'WARN' { 'Yellow' }
            'SKIP' { 'DarkGray' }
            default { 'White' }
        }
        Write-Host ($fmt -f $row.Scope, $row.Step, $row.Status, $row.Duration, $row.Detail) -ForegroundColor $color
    }
}

# ---------------------------------------------------------------------------
# Main entry
# ---------------------------------------------------------------------------
$repoRoot = Get-RepoRoot
$defaultAllScopes = @('gofmt', 'go', 'swagger', 'lint', 'frontend', 'compose', 'docreader')
$validScopes = @('all') + $defaultAllScopes + @('service-docker')

$requestedScopes = New-Object 'System.Collections.Generic.List[string]'
foreach ($entry in $Scope) {
    foreach ($part in ($entry -split ',')) {
        $norm = $part.Trim().ToLowerInvariant()
        if (-not $norm) {
            continue
        }
        if ($validScopes -notcontains $norm) {
            Write-Host ("Invalid -Scope value '{0}'. Valid scopes: {1}" -f $norm, ($validScopes -join ', ')) -ForegroundColor Red
            exit 2
        }
        $requestedScopes.Add($norm)
    }
}
if ($requestedScopes.Count -eq 0) {
    $requestedScopes.Add('all')
}

$explicitLint = $requestedScopes.Contains('lint')

$scopesToRun = New-Object 'System.Collections.Generic.List[string]'
foreach ($norm in $requestedScopes) {
    if ($norm -eq 'all') {
        foreach ($d in $defaultAllScopes) {
            if (-not $scopesToRun.Contains($d)) {
                $scopesToRun.Add($d)
            }
        }
    } else {
        if (-not $scopesToRun.Contains($norm)) {
            $scopesToRun.Add($norm)
        }
    }
}

Write-Host ("Mivo Check Runner | Repo: {0}" -f $repoRoot) -ForegroundColor Cyan
Write-Host ("Scopes: {0}" -f ($scopesToRun -join ', ')) -ForegroundColor DarkGray

Push-Location -LiteralPath $repoRoot
try {
    foreach ($activeScope in $scopesToRun) {
        try {
            switch ($activeScope) {
                'gofmt'          { Invoke-GofmtScope }
                'go'             { Invoke-GoScope }
                'swagger'        { Invoke-SwaggerScope }
                'lint'           { Invoke-LintScope -ExplicitlyRequested:$explicitLint }
                'frontend'       { Invoke-FrontendScope -RepoRoot $repoRoot }
                'compose'        { Invoke-ComposeScope -RepoRoot $repoRoot }
                'docreader'      { Invoke-DocreaderScope -RepoRoot $repoRoot }
                'service-docker' { Invoke-ServiceDockerScope -RepoRoot $repoRoot }
                default          { throw "Unsupported scope: $activeScope" }
            }
        } catch {
            $errMsg = $_.Exception.Message
            Write-Host ("[ERROR] Scope '{0}' threw an unexpected error: {1}" -f $activeScope, $errMsg) -ForegroundColor Red
            Add-CheckResult -ScopeName $activeScope -StepName 'unhandled-error' -Status 'FAIL' -DurationSeconds 0 -Detail $errMsg
        }
    }
} finally {
    Pop-Location
}

Write-SummaryTable

$failCount = @($script:Results | Where-Object { $_.Status -eq 'FAIL' }).Count
$warnCount = @($script:Results | Where-Object { $_.Status -eq 'WARN' }).Count
$passCount = @($script:Results | Where-Object { $_.Status -eq 'PASS' }).Count

Write-Host ''
if ($failCount -gt 0) {
    Write-Host ("RESULT: FAILED ({0} failed, {1} passed, {2} warning(s))" -f $failCount, $passCount, $warnCount) -ForegroundColor Red
    exit 1
}

if ($warnCount -gt 0) {
    Write-Host ("RESULT: PASSED WITH WARNINGS ({0} passed, {1} warning(s))" -f $passCount, $warnCount) -ForegroundColor Yellow
    exit 0
}

Write-Host ("RESULT: ALL CHECKS PASSED ({0} passed)" -f $passCount) -ForegroundColor Green
exit 0
