CREATE TABLE `active_storage_attachments` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `blob_id` bigint NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `name` varchar(255) NOT NULL,
  `record_id` bigint NOT NULL,
  `record_type` varchar(255) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `index_active_storage_attachments_uniqueness` (`record_type`,`record_id`,`name`,`blob_id`),
  KEY `index_active_storage_attachments_on_blob_id` (`blob_id`),
  CONSTRAINT `fk_rails_c3b3935057` FOREIGN KEY (`blob_id`) REFERENCES `active_storage_blobs` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
CREATE TABLE `active_storage_blobs` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `byte_size` bigint NOT NULL,
  `checksum` varchar(255) DEFAULT NULL,
  `content_type` varchar(255) DEFAULT NULL,
  `created_at` datetime(6) NOT NULL,
  `filename` varchar(255) NOT NULL,
  `key` varchar(255) NOT NULL,
  `metadata` text,
  `service_name` varchar(255) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `index_active_storage_blobs_on_key` (`key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
CREATE TABLE `active_storage_variant_records` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `blob_id` bigint NOT NULL,
  `variation_digest` varchar(255) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `index_active_storage_variant_records_uniqueness` (`blob_id`,`variation_digest`),
  CONSTRAINT `fk_rails_993965df05` FOREIGN KEY (`blob_id`) REFERENCES `active_storage_blobs` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
CREATE TABLE `ar_internal_metadata` (
  `key` varchar(255) NOT NULL,
  `value` varchar(255) DEFAULT NULL,
  `created_at` datetime(6) NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
CREATE TABLE `binary_assets` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `byte_size` bigint NOT NULL,
  `checksum` varchar(255) NOT NULL,
  `content_type` varchar(255) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `file_import_id` bigint NOT NULL,
  `file_name` varchar(255) NOT NULL,
  `idempotency_key` varchar(255) NOT NULL,
  `metadata` json DEFAULT NULL,
  `reassembled_checksum` varchar(255) DEFAULT NULL,
  `reassembled_s3_key` varchar(255) DEFAULT NULL,
  `status` varchar(255) NOT NULL DEFAULT 'pending',
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `index_binary_assets_on_idempotency_key` (`idempotency_key`),
  KEY `index_binary_assets_on_file_import_id` (`file_import_id`),
  KEY `index_binary_assets_on_status` (`status`),
  CONSTRAINT `fk_rails_ed1a7f652e` FOREIGN KEY (`file_import_id`) REFERENCES `file_imports` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
CREATE TABLE `file_import_chunks` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `byte_size` bigint NOT NULL DEFAULT '0',
  `checksum` varchar(255) DEFAULT NULL,
  `chunk_index` int NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `end_byte` bigint DEFAULT NULL,
  `end_row` int DEFAULT NULL,
  `error_details` json DEFAULT NULL,
  `failed_rows` int NOT NULL DEFAULT '0',
  `file_import_id` bigint NOT NULL,
  `lock_version` int NOT NULL DEFAULT '0',
  `processed_rows` int NOT NULL DEFAULT '0',
  `retry_count` int NOT NULL DEFAULT '0',
  `s3_key` varchar(255) NOT NULL,
  `start_byte` bigint DEFAULT NULL,
  `start_row` int DEFAULT NULL,
  `status` varchar(255) NOT NULL DEFAULT 'pending',
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `index_file_import_chunks_on_file_import_id_and_chunk_index` (`file_import_id`,`chunk_index`),
  KEY `index_file_import_chunks_on_file_import_id` (`file_import_id`),
  KEY `index_file_import_chunks_on_status` (`status`),
  CONSTRAINT `fk_rails_023de4a8ef` FOREIGN KEY (`file_import_id`) REFERENCES `file_imports` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
CREATE TABLE `file_imports` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `byte_size` bigint NOT NULL DEFAULT '0',
  `content_type` varchar(255) DEFAULT NULL,
  `created_at` datetime(6) NOT NULL,
  `error_message` text,
  `failed_bytes` bigint NOT NULL DEFAULT '0',
  `failed_rows` int NOT NULL DEFAULT '0',
  `file_name` varchar(255) NOT NULL,
  `idempotency_key` varchar(255) NOT NULL,
  `input_kind` varchar(255) NOT NULL DEFAULT 'csv',
  `processed_bytes` bigint NOT NULL DEFAULT '0',
  `processed_rows` int NOT NULL DEFAULT '0',
  `reassembled_checksum` varchar(255) DEFAULT NULL,
  `reassembled_s3_key` varchar(255) DEFAULT NULL,
  `remaining_chunks` int NOT NULL DEFAULT '0',
  `s3_prefix` varchar(255) DEFAULT NULL,
  `source_checksum` varchar(255) DEFAULT NULL,
  `status` varchar(255) NOT NULL DEFAULT 'pending',
  `target_kind` varchar(255) NOT NULL,
  `total_bytes` bigint NOT NULL DEFAULT '0',
  `total_chunks` int NOT NULL DEFAULT '0',
  `total_rows` int NOT NULL DEFAULT '0',
  `updated_at` datetime(6) NOT NULL,
  `user_id` bigint NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `index_file_imports_on_idempotency_key` (`idempotency_key`),
  KEY `index_file_imports_on_input_kind` (`input_kind`),
  KEY `index_file_imports_on_status` (`status`),
  KEY `index_file_imports_on_user_id_and_created_at` (`user_id`,`created_at`),
  KEY `index_file_imports_on_user_id` (`user_id`),
  CONSTRAINT `fk_rails_7ec54ae0dd` FOREIGN KEY (`user_id`) REFERENCES `users` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
CREATE TABLE `jwt_denylists` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `created_at` datetime(6) NOT NULL,
  `exp` datetime(6) DEFAULT NULL,
  `jti` varchar(255) DEFAULT NULL,
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `index_jwt_denylists_on_jti` (`jti`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
CREATE TABLE `ledger_entries` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `account_code` varchar(16) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `credit` decimal(14,2) NOT NULL DEFAULT '0.00',
  `debit` decimal(14,2) NOT NULL DEFAULT '0.00',
  `description` varchar(255) DEFAULT NULL,
  `file_import_id` bigint NOT NULL,
  `idempotency_key` varchar(255) NOT NULL,
  `posted_on` date NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `index_ledger_entries_on_idempotency_key` (`idempotency_key`),
  KEY `index_ledger_entries_on_file_import_id` (`file_import_id`),
  KEY `index_ledger_entries_on_posted_on_and_account_code` (`posted_on`,`account_code`),
  CONSTRAINT `fk_rails_a3486a6930` FOREIGN KEY (`file_import_id`) REFERENCES `file_imports` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
CREATE TABLE `sales_records` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `amount` decimal(14,2) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  `customer_code` varchar(32) NOT NULL,
  `file_import_id` bigint NOT NULL,
  `idempotency_key` varchar(255) NOT NULL,
  `memo` varchar(255) DEFAULT NULL,
  `product_code` varchar(32) NOT NULL,
  `quantity` int NOT NULL,
  `recorded_on` date NOT NULL,
  `unit_price` decimal(12,2) NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `index_sales_records_on_idempotency_key` (`idempotency_key`),
  KEY `index_sales_records_on_file_import_id` (`file_import_id`),
  KEY `index_sales_records_on_recorded_on_and_customer_code` (`recorded_on`,`customer_code`),
  CONSTRAINT `fk_rails_8b983fa8ed` FOREIGN KEY (`file_import_id`) REFERENCES `file_imports` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
CREATE TABLE `schema_migrations` (
  `version` varchar(255) NOT NULL,
  PRIMARY KEY (`version`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
CREATE TABLE `users` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `created_at` datetime(6) NOT NULL,
  `email` varchar(255) NOT NULL DEFAULT '',
  `encrypted_password` varchar(255) NOT NULL DEFAULT '',
  `name` varchar(255) DEFAULT NULL,
  `remember_created_at` datetime(6) DEFAULT NULL,
  `reset_password_sent_at` datetime(6) DEFAULT NULL,
  `reset_password_token` varchar(255) DEFAULT NULL,
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `index_users_on_email` (`email`),
  UNIQUE KEY `index_users_on_reset_password_token` (`reset_password_token`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
INSERT INTO `schema_migrations` VALUES ('20260415233031'),('20260415233033'),('20260415233843'),('20260415233845'),('20260415233846'),('20260415233848'),('20260415235632'),('20260424223225'),('20260506000000'),('20260506000001'),('20260507000000');
