CREATE TABLE selftest_b (id bigint PRIMARY KEY, a_id bigint REFERENCES selftest_a (id));
