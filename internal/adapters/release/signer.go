package release

// Signer is the public half of the release key, as one allowed-signers line:
//
//	cactustrade-release namespaces="cactustrade-release" ssh-ed25519 AAAA… cactustrade-release
//
// It is the same line as scripts/allowed_signers and the SIGNER of setup.sh and setup.ps1
// (TestReleaseSignerAgrees keeps the four equal). Empty until the owner publishes the key
// (RUNBOOK "Releases"): until then no upgrade is ever installed, from the app or the command.
const Signer = ""
