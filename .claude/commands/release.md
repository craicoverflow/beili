Release a new version of Béilí by committing staged changes, updating the changelog, tagging, and pushing to GitHub.

## Steps

1. **Determine the new version**
   - Read the current version from `addon/config.yaml`
   - Suggest the next patch version (e.g. `1.3.4` → `1.3.5`) and ask the user to confirm or provide a different version

2. **Summarise staged changes**
   - Run `git diff --cached` to review what is staged
   - If nothing is staged, run `git status` and ask the user which files to stage

3. **Update CHANGELOG.md**
   - Add a new section at the top of the existing version group (or start a new group if the minor version changed) for the new version
   - Write concise, user-facing bullet points describing the staged changes — no internal chore/bump commits
   - Show the user the proposed changelog entry and ask them to confirm or edit it before continuing

4. **Commit the changes**
   - Commit `CHANGELOG.md` with whatever the user had staged, with a message describing the change. Do not bump the version by hand

5. **Release**
   - Run `scripts/release.sh <version>` (needs no `make`). It bumps `addon/config.yaml`, commits, tags, builds and pushes the image, then pushes `main` and the tag to GitHub
   - Don't pipe it into `tail` or similar without `pipefail`: that hides a failure
   - If it fails, fix the cause and run the same command again
   - Confirm success to the user. Production picks the new image up daily, or at once with `docker compose pull && docker compose up -d` in `~/services/beili` followed by `docker exec nginx-proxy-manager nginx -s reload`
