# pairmux PowerShell shim: passed to `pwsh -NoExit -EncodedCommand` (or Windows
# PowerShell), so it runs after the user's profile and is not subject to the
# script execution policy. It wraps whatever prompt the profile installed and
# emits OSC 133 command-end (D;exit) and prompt-start (A) marks around it. The
# first prompt follows no command, so it emits A only.
#
# It also turns off PSReadLine's inline prediction (PSReadLine 2.1+, on by
# default since 2.2.6 and in pwsh 7): after each typed character it draws a
# dimmed suggestion from the history, which pairmux's typed commands share.
# That text lands in the terminal's output ahead of the command's own, where
# `run` cannot tell it from the echo. Only this shell's option is changed.
if (-not $global:__pairmux_hooked) {
    $global:__pairmux_hooked = $true
    $global:__pairmux_first = $true
    $global:__pairmux_prompt = $function:prompt
    # Runs until PSReadLine is loaded (the host may load it after this script
    # and before the first prompt). It looks the cmdlet up on the loaded
    # module, never by command discovery, which can scan every module on
    # PSModulePath, and leaves a PSReadLine without predictions alone.
    $global:__pairmux_predict = $true
    $global:__pairmux_no_predict = {
        $m = Get-Module PSReadLine
        if (-not $m) { return }
        $global:__pairmux_predict = $false
        $c = $m.ExportedCmdlets['Set-PSReadLineOption']
        if ($c -and $c.Parameters.ContainsKey('PredictionSource')) {
            try { & $c -PredictionSource None } catch { }
        }
    }
    & $global:__pairmux_no_predict
    if (-not $Host.UI.SupportsVirtualTerminal) {
        # Windows PowerShell may leave VT processing off, which would print the
        # marks as text instead of passing them to the terminal.
        try {
            Add-Type -Namespace PairMux -Name Console -MemberDefinition @'
[DllImport("kernel32.dll")] public static extern System.IntPtr GetStdHandle(int h);
[DllImport("kernel32.dll")] public static extern bool GetConsoleMode(System.IntPtr h, out int m);
[DllImport("kernel32.dll")] public static extern bool SetConsoleMode(System.IntPtr h, int m);
'@
            $h = [PairMux.Console]::GetStdHandle(-11)
            $m = 0
            if ([PairMux.Console]::GetConsoleMode($h, [ref]$m)) {
                [void][PairMux.Console]::SetConsoleMode($h, $m -bor 4)
            }
        } catch { }
    }
    function global:prompt {
        $ok = $?
        $lec = $global:LASTEXITCODE
        if ($global:__pairmux_predict) { & $global:__pairmux_no_predict }
        $e = [char]27
        $b = [char]7
        $marks = ''
        if ($global:__pairmux_first) {
            $global:__pairmux_first = $false
        } else {
            $code = 1
            if ($ok) { $code = 0 } elseif ($lec -is [int] -and $lec -ne 0) { $code = $lec }
            $marks = "$e]133;D;$code$b"
        }
        $text = & $global:__pairmux_prompt
        $global:LASTEXITCODE = $lec
        "$marks$e]133;A$b$text"
    }
}
