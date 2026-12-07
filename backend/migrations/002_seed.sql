INSERT INTO products (sku, name, price, stock, is_active) VALUES
 ('KB-001','Mechanical Keyboard',750000,40,true),
 ('MS-001','Wireless Mouse',185000,60,true),
 ('MN-24','Monitor 24 inch IPS',1850000,15,true),
 ('HUB-7','USB-C Hub 7-in-1',320000,25,true),
 ('CB-HDMI2','HDMI Cable 2m',65000,120,true),
 ('SSD-512','NVMe SSD 512GB',890000,30,true),
 ('SSD-1T','NVMe SSD 1TB',1450000,8,true),
 ('RAM-16','DDR4 RAM 16GB',560000,22,true),
 ('WC-1080','Webcam 1080p',430000,9,true),
 ('HS-001','Gaming Headset',390000,35,true),
 ('LP-STD','Laptop Stand',210000,18,true),
 ('PW-65','65W GaN Charger',275000,50,true),
 ('UPS-650','UPS 650VA',780000,12,true),
 ('VGA-OLD','Legacy VGA Adapter',45000,3,false);

INSERT INTO stock_movements (product_id,type,qty,note,created_at)
SELECT id,'in',stock,'Initial stock', now() - interval '3 days' FROM products WHERE stock > 0;

INSERT INTO sales_orders (customer,total,created_at) VALUES ('PT Sinar Abadi',2055000, now() - interval '2 days');
INSERT INTO sales_order_items (order_id,sku,qty,unit_price) VALUES (1,'KB-001',2,750000),(1,'MS-001',3,185000);
INSERT INTO sales_orders (customer,total,created_at) VALUES ('CV Maju Bersama',1215000, now() - interval '5 hours');
INSERT INTO sales_order_items (order_id,sku,qty,unit_price) VALUES (2,'CB-HDMI2',5,65000),(2,'SSD-512',1,890000);

UPDATE products p SET stock = p.stock - i.qty FROM sales_order_items i WHERE i.sku = p.sku;
INSERT INTO stock_movements (product_id,type,qty,note,created_at)
SELECT p.id,'out',i.qty,'Sales order #'||i.order_id, o.created_at
FROM sales_order_items i JOIN products p ON p.sku=i.sku JOIN sales_orders o ON o.id=i.order_id;
