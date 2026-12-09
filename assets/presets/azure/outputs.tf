locals {
  # Relative to the deployment directory.
  key_file_name = "node_access.pem"

  deployment_secrets = {
    bucketfs = {
      bfsdefault = {
        buckets = {
          default = {
            read  = { username = "r", password = random_password.bucketfs_read.result }
            write = { username = "w", password = random_password.bucketfs_write.result }
          }
        }
      }
    }
    adminUiUsername = "admin"
    adminUiPassword = local.adminui_password_final
    dbUsername      = "sys"
    dbPassword      = local.db_password_final
  }
}

output "nodes" {
  description = "Deployment details of each node"
  value = {
    for k, vm in azurerm_linux_virtual_machine.nodes :
    k => {
      publicIp         = azurerm_public_ip.nodes[k].ip_address
      privateIp        = azurerm_network_interface.nodes[k].private_ip_address
      instanceId       = vm.id
      dnsName          = azurerm_public_ip.nodes[k].fqdn
      availabilityZone = ""
      ssh = {
        username = "ubuntu"
        keyName  = local.ssh_key_name
        keyFile  = local.key_file_name
        port     = "22"
        command  = "ssh -i ${local.key_file_name} ubuntu@${azurerm_public_ip.nodes[k].ip_address} -p 22"
      }
      access = {
        kind    = "ssh"
        user    = "ubuntu"
        port    = "22"
        keyFile = local.key_file_name
      }
      tlsCert = tls_locally_signed_cert.tls_cert.cert_pem
      database = {
        dbPort = "8563"
        uiPort = "8443"
        url    = "https://${azurerm_public_ip.nodes[k].ip_address}:8443"
      }
    }
  }
}

output "secrets" {
  description = "Deployment secrets"
  value       = local.deployment_secrets
  sensitive   = true
}

resource "local_file" "private_key" {
  filename        = "${path.module}/../../${local.key_file_name}"
  content         = tls_private_key.ssh_key.private_key_pem
  file_permission = "0600"
}
