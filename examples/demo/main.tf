terraform {
  backend "local" {}
}

variable "service" {
  type = string
}

variable "zones" {
  type    = set(string)
  default = ["east"]
}

# Built into Terraform. The only change is a local state record per zone.
resource "terraform_data" "replica" {
  for_each = var.zones
  input = {
    service     = var.service
    environment = terraform.workspace
    zone        = each.key
  }
}
