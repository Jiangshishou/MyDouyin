#Requires -Version 5.1
$ErrorActionPreference = 'Stop'

$upstreamUrl = 'https://github.com/margbug01/MyDouyin.git'

git rev-parse --show-toplevel | Out-Null
if ($LASTEXITCODE -ne 0) {
    throw '请在 Git 仓库目录中运行此脚本。'
}

$hasUpstream = $true
git remote get-url upstream 2>$null | Out-Null
if ($LASTEXITCODE -ne 0) {
    $hasUpstream = $false
}
if (-not $hasUpstream) {
    git remote add upstream $upstreamUrl
}

Write-Host '正在拉取上游更新 (upstream/main)...'
git fetch upstream main --prune
if ($LASTEXITCODE -ne 0) {
    throw '拉取 upstream/main 失败。'
}

$dirty = git status --porcelain
if ($dirty) {
    throw '当前工作区有未提交修改，请先 commit 或 stash 后再同步上游。'
}

$ahead = [int](git rev-list --count HEAD..upstream/main)
if ($ahead -eq 0) {
    Write-Host '当前已是最新，与 upstream/main 同步。'
    exit 0
}

Write-Host "发现 $ahead 个上游新提交，开始合并..."
git merge --no-edit upstream/main
if ($LASTEXITCODE -ne 0) {
    Write-Warning '合并发生冲突，请解决冲突后执行 git commit，再执行 git push origin main。'
    Write-Warning '如需放弃本次合并，可执行：git merge --abort'
    exit 1
}

Write-Host '合并成功！可执行 git push origin main 推送到你的 Fork 仓库。'
