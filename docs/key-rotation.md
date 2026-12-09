# Rotate API keys

Check `openai --version` first. CLI v1.63.1 supports [Admin key rotation](#admin-keys) with private file delivery.
It lacks `rotation-plan` and the service account `--secret-output` options below.
Do not remove those options to work around an error. The command might expose a secret.

On builds that support them, these previews run offline and make no changes.

```sh
openai org keys rotation-plan --owner service-account --project-id proj_example --service-account-id user_example
openai org keys rotation-plan --owner admin
openai org keys rotation-plan --owner user --project-id proj_example
```

Use `--key-id` for the old key ID. Never enter a secret as an ID.
Use `--format json` for a structured checklist. Replace uppercase placeholders before running the suggested commands.
The preview uses the IDs you supply. It cannot verify ownership or access.
It uses the selected organization and project, including saved profile values and explicit organization or project headers.
It stops on custom endpoints or headers that it cannot safely reproduce.

Key lookups return metadata. Admin and project key responses omit permission scopes.
Project responses can omit spend limits. A missing field does not mean unlimited access.
Verify each applicable setting in Platform or trusted configuration. Stop if any setting remains unknown.

## Service account

Use an Admin key with the necessary project permissions. Keep the same organization and project throughout the procedure.
The examples use a one-day expiration. Select the correct expiration, scopes and spend limit for your workload.

1. Identify the existing key.

   ```sh
   openai projects api-keys list --project-id proj_example
   ```

2. Check its ID, owner and available expiration metadata.

   ```sh
   openai projects api-keys retrieve --project-id proj_example --api-key-id key_old --format json
   ```

3. Verify the old scopes and spend limit in Platform or trusted configuration. Stop if unknown.

4. Confirm the service account ID matches the key owner.

   ```sh
   openai projects service-accounts retrieve --project-id proj_example --service-account-id user_example
   ```

5. Prepare a private directory. On macOS or Linux, use a new directory outside your repository.

   ```sh
   mkdir -m 700 ./private
   ```

6. Create the replacement. This example grants read-only access. The CLI does not copy previous restrictions or spend limits.

   ```sh
   openai projects service-accounts api-keys create --project-id proj_example --service-account-id user_example \
     --name reports-next --scope api.all.read --expires-in-seconds 86400 \
     --secret-output ./private/replacement.json
   ```

   Repeat `--scope` for individual scopes. Check `openai projects service-accounts api-keys create --help` for spend-limit flags.
   If the API rejects the replacement, keep the old key active.

7. Confirm the new key ID and owner from the returned metadata.

   ```sh
   openai projects api-keys retrieve --project-id proj_example --api-key-id key_new --format json
   ```

8. Verify replacement scopes and spend limit in Platform or trusted configuration. Stop if unknown.
9. Import the saved JSON field `value` into your secret manager.
10. Deploy the replacement to each workload.
11. Verify a normal workload operation with only the replacement available. A metadata lookup cannot prove workload access.
12. Remove the local copy after you confirm secure storage.
13. Optionally revoke the **old** key by ID after every workload passes. Stop if the IDs match.

    ```sh
    openai projects api-keys delete --project-id proj_example --api-key-id key_old
    ```

14. Confirm the new key remains in the project inventory.

    ```sh
    openai projects api-keys list --project-id proj_example
    ```

Inventory tracks key records. It cannot prove when a revoked key lost access.

## Admin keys

Use `openai admin admin-api-keys list` to identify the old key.
Use Platform if you need restricted permissions. The CLI exposes a name and expiration for Admin key creation.
Keep another valid Admin credential available throughout rotation.
Create a private directory named `private` outside your repository before running the example.
Run the command from its parent directory. The replacement filename must be unused.

1. Review the existing Admin key metadata.

   ```sh
   openai admin admin-api-keys retrieve --key-id key_old --format json
   ```

2. Verify the old permissions in Platform or trusted configuration. Stop if unknown.
3. Create a replacement only if its permissions meet your requirements.

   ```sh
   openai admin admin-api-keys create --name reports-next --expires-in-seconds 86400 \
     --secret-output ./private/admin-replacement.json
   ```

4. Verify replacement permissions in Platform or trusted configuration. Stop if unknown.
5. Import the saved JSON field `value` into your secret manager.
6. Deploy the replacement.
7. Verify each Admin operation your workload needs with only the replacement available.
8. Remove the local copy after you confirm secure storage.
9. Optionally revoke the **old** key by ID.

   ```sh
   openai admin admin-api-keys delete --key-id key_old
   ```

## User-owned project keys

The project API supports listing, retrieving, updating and deleting existing keys.
The user must create their replacement in Platform. Updating scopes or expiration does not rotate the secret.
Follow the same deployment and verification steps before any optional deletion.

## New service accounts

Creating an account can also issue a key. The saved response contains the secret in `api_key.value`.

```sh
openai projects service-accounts create --project-id proj_example --name reports \
  --expires-in-seconds 86400 --secret-output ./private/initial.json
```

To create an account without default roles or an initial key, omit `--secret-output`.

```sh
openai projects service-accounts create --project-id proj_example --name reports --create-service-account-only=true
```

## Output and recovery

- `--secret-output PATH` saves the complete JSON response to a new private file. The receipt excludes the secret.
- `--secret-output stdout` requires redirected stdout and explicit `--format json` or `--format jsonl`. Use a trusted consumer.
- Admin key creation always requires a destination. Terminal text also requires one for service account keys, including explicit `--format text`.
- Existing service account scripts can still receive secrets through pipes, explicit machine formats, transforms and raw output.
- Private delivery rejects debug options, transforms and raw output. It never follows redirects or retries creation.
- If you lose a response, inspect the destination and list the keys before trying again.
- If the CLI saved the file but lost the receipt, use the saved file. Do not issue another key.
- If you cannot recover the new secret, identify the new key before revoking it. Keep the working key active.
