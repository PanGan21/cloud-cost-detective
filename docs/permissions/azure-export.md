# Azure billing export: minimum access

An Azure billing export connection reads the files of a Cost Management export of the type "Cost and usage (FOCUS)". Azure writes these files to a container of a storage account.

## The two operations

| Operation | Request | Use |
|---|---|---|
| List Blobs | `GET /<container>?restype=container&comp=list` | The test and the fetch list the export path. The list gives the manifests and the data files with their ETag, size, and time of change. |
| Get Blob | `GET /<container>/<export path><blob>` | The test and the fetch read the manifests. The fetch reads the data files of each changed month. |

The tool sends only these two operations, on the container of the connection and under the export path. A guard in the tool blocks each other operation before it leaves the computer. The export path is `<folder>/<export name>/`, or `<export name>/` with no folder.

## Access

Use one of these two types of access. Both give read access only.

- **Azure CLI on this computer.** Give your account the role Storage Blob Data Reader on the container. The role permits List Blobs and Get Blob and no write. The tool gets a token from `az account get-access-token`. Thus the connection needs a server on `127.0.0.1`.
- **SAS token.** Make a user delegation SAS token for the container with only the permissions Read and List. The tool refuses a token with other permissions. It also refuses a token for another resource and an expired token. A user delegation SAS token is valid for at most 7 days. For a longer time, use the Azure CLI sign-in.

## Why the tool does not accept the account key

The account key gives write access to the full storage account, also to the other containers. Thus the tool does not accept it.

A SAS token without `--as-user --auth-mode login` is a service SAS token. The account key signs it. This is not good, for these reasons:

- To make the token, the user needs the permission to list the account keys. This permission also gives write access.
- The token fails when shared key access of the storage account is off.
- Only a new account key stops a leaked token. A new key also stops all other users of the old key.

A user delegation SAS token uses the Microsoft Entra sign-in of the user. Its permissions cannot be more than the permissions of the user, and the user can revoke the user delegation keys.

## Steps

The setup helper gives these steps with the values of the connection. Settings shows them under "How to create the export". `ccd connections setup NAME` prints them.

1. Open Cost Management in the Azure portal, at the scope of your billing account. Select Exports, then Create.
2. Select the template Cost and usage (FOCUS) and the frequency Daily export of month-to-date costs. Type the export name, for example `focus-daily`.
3. Select the storage account, the container, and the directory.
4. Select the format Parquet with Snappy compression, and select Overwrite data. Select Create, then Run now.
5. For each earlier month that you want, open the export, select Export selected dates, and select the month. Azure accepts up to 13 earlier months.
6. With the Azure CLI sign-in, give your account the role Storage Blob Data Reader on the container: `az role assignment create --assignee USER --role "Storage Blob Data Reader" --scope /subscriptions/SUBSCRIPTION/resourceGroups/GROUP/providers/Microsoft.Storage/storageAccounts/ACCOUNT/blobServices/default/containers/CONTAINER`
7. With a SAS token, make a user delegation SAS token for the container with only Read and List: `az storage container generate-sas --account-name ACCOUNT --name CONTAINER --permissions rl --https-only --expiry DATE --as-user --auth-mode login --output tsv`. Then store the token as the secret.
8. Test the connection.

An export at the scope of the billing account or the billing profile has the cost of all subscriptions. The months of an export at a smaller scope, for example a subscription, replace the months of the full billing account.
