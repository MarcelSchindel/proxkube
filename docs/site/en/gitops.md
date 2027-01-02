# GitOps
Your apps follow a Git repository.

With GitOps the state of your apps is in files. You change one, and the cluster does the same. You can read every change later and take it back. You do not need it to use proxkube.

**Gitea** stores the files. **Argo CD** or **Flux** brings them into the cluster. Argo CD has an interface in the browser, Flux is leaner and has none.

## Set it up

```
proxkube addon install gitea
proxkube addon install argocd      # or flux
proxkube gitops plan               # a preview, changes nothing
proxkube gitops setup
```

In the Windows app it is on the page **GitOps**, with the same preview. Apps can restart once.

## What follows Git

| Group | What it means |
|---|---|
| **Follows Git** | apps such as Homepage, monitoring, Uptime Kuma and Vaultwarden. Changes arrive within minutes |
| **Is compared only** | the foundation, such as storage and network. You see when it differs. Git cannot change it, so a mistake there takes nothing down |
| **Not in Git** | add-ons that need a password in their values, such as Gitea and Authentik |

Some add-ons can be moved into the first group: `proxkube gitops follow falco on`.

## Change something

On the page **GitOps** under **Values**, in Gitea in the repository `proxkube/cluster`, or with your own Git program.

> [!WARNING]
> Never write a password into a file in Git. It would stay in the history for ever. proxkube refuses to save such a file, Gitea does not.

## Take it back

```
proxkube gitops history homepage
proxkube gitops rollback homepage --id 1a2b3c4d5e
```

The earlier state is written as a new change, so the history stays complete. The data of the app does not change.

## Updates

Update add-ons with proxkube as before. It writes the new state into Git. What you have changed there yourself is kept.

## Argo CD: do not use the delete button

It removes the app from the cluster. proxkube blocks the button once Argo CD has been updated with version 1.6.71 or newer. To end GitOps, use this instead. All apps keep running:

```
proxkube gitops off
```

To change between Argo CD and Flux, switch it off and set it up again with the other one.
