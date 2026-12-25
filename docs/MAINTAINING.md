# Maintain Rekku

These steps are for the maintainer of this repository. To install Rekku, follow the [README](../README.md).

## Upload a build to TestFlight

1. Set your own values in `config/Local.xcconfig`. The iOS bundle ID must have an app record in App Store Connect.
2. Run `just testflight`.
3. Commit the new build number in `ios/project.yml`.

`just testflight` adds 1 to `CURRENT_PROJECT_VERSION` in `ios/project.yml`, archives a Release build in `build/Rekku.xcarchive`, and uploads it. If the archive fails, the recipe restores the old build number. If only the upload fails, run `just testflight-upload` to try again with the same archive.

A Release build uses the production APNs server. A build that Xcode installs on a device uses the sandbox server. The app tells the Mac server which one applies, so you do not have to set it.

To install the Mac app and upload a TestFlight build together, run `just release`.

## Follow a new Chasm release

`just chasm-bridge` gives users the `main` branch of [the Chasm fork](https://github.com/ChristianVilen/chasm). Update that branch after each Chasm release.

1. Install the new Chasm release, and keep Chasm open.
2. Run `just chasm-sync`. It rebases the fork in `chasm/`, builds and checks the bridge, and records new test examples.
3. If the rebase has a conflict, the script stops the rebase and restores the branch. Do the same rebase yourself in `chasm/`, fix the conflict, then run `just chasm-sync` again.
4. Review and commit the changes in `server/internal/chasm/testdata`.
5. Push the fork with `git -C chasm push --force-with-lease`.

`just chasm-sync` reads from the Chasm that you use every day. It sends no commands to it.

## Update Xcode

When a new Xcode has a new Swift version, set the same version in the `container` line of `.github/workflows/ci.yml`. `swift --version` shows it.
